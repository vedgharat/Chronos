// Package app wires the server and worker entry points to local infrastructure.
package app

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	spec "chronos/api"
	"chronos/fixtures"
	"chronos/internal/api"
	"chronos/internal/auth"
	"chronos/internal/integrity"
	"chronos/internal/jobs"
	"chronos/internal/persistence"
	"chronos/internal/storage"

	"golang.org/x/sys/unix"
)

func Run(workerOnly bool) error {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	demo := os.Getenv("CHRONOS_DEMO") == "1"
	address := env("CHRONOS_ADDR", "127.0.0.1:8080")
	origin := env("CHRONOS_ORIGIN", "http://127.0.0.1:8080")
	if err := validateNetwork(address, origin, demo); err != nil {
		return err
	}
	dsn := os.Getenv("CHRONOS_DATABASE_URL")
	if dsn == "" {
		return errors.New("set CHRONOS_DATABASE_URL to a local PostgreSQL database")
	}
	defaultData := ".local/data"
	if demo {
		defaultData = ".local/demo-data"
	}
	data := env("CHRONOS_DATA", defaultData)
	root, err := storage.Open(data)
	if err != nil {
		return err
	}
	_ = root.Close()
	vault, err := storage.Open(filepath.Join(data, "vault"))
	if err != nil {
		return err
	}
	defer vault.Close()
	exports, err := storage.Open(filepath.Join(data, "bundles"))
	if err != nil {
		return err
	}
	defer exports.Close()
	temp := filepath.Join(data, "staging")
	if err := os.MkdirAll(temp, 0o700); err != nil {
		return err
	}

	startup, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	db, err := connect(startup, dsn)
	if err != nil {
		return err
	}
	defer db.Pool.Close()
	if err := db.Migrate(startup); err != nil {
		return err
	}
	workspace, name := "default", "Local workspace"
	if demo {
		workspace, name = "demo", "Synthetic investigation"
	}
	if err := db.EnsureWorkspace(startup, workspace, name, demo); err != nil {
		return err
	}
	if err := db.PublishTime(startup, workspace); err != nil {
		return err
	}
	enrollment := ""
	if !demo && !workerOnly {
		var present bool
		if err := db.Pool.QueryRow(startup, `SELECT EXISTS(SELECT 1 FROM memberships WHERE workspace=$1)`, workspace).Scan(&present); err != nil {
			return err
		}
		if !present {
			path := filepath.Join(data, "enrollment.token")
			enrollment, err = localToken(path)
			if err != nil {
				return err
			}
			slog.Info("local administrator enrollment available", "token_file", path)
		}
	}
	privatePath, publicPath := filepath.Join(data, "signing.pem"), filepath.Join(data, "trusted-public.pem")
	if !workerOnly {
		if err := ensureSigningKeys(privatePath, publicPath); err != nil {
			return err
		}
	}
	key, err := integrity.LoadPrivateKey(privatePath)
	if err != nil {
		return err
	}
	public, err := integrity.LoadPublicKey(publicPath)
	if err != nil {
		return err
	}
	if !bytes.Equal(public, key.Public().(ed25519.PublicKey)) {
		return errors.New("Chronos signing keys do not match")
	}
	work := workerOnly || os.Getenv("CHRONOS_EXTERNAL_WORKER") != "1"
	queue, err := jobs.New(db, vault, exports, key, temp, work)
	if err != nil {
		return err
	}
	if setting := os.Getenv("CHRONOS_WORKSPACE_EVIDENCE_BYTES"); setting != "" {
		n, err := strconv.ParseInt(setting, 10, 64)
		if err != nil || n < jobs.MaxUpload {
			return errors.New("workspace evidence quota must be an integer of at least 32 MiB")
		}
		queue.SetWorkspaceQuota(n)
	}
	if work {
		if err := queue.Client.Start(ctx); err != nil {
			return err
		}
		defer func() {
			shutdown, closeCancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer closeCancel()
			_ = queue.Client.Stop(shutdown)
		}()
	}
	if workerOnly {
		slog.Info("worker started")
		<-ctx.Done()
		return nil
	}
	allow, err := fixtures.Allowlist()
	if err != nil {
		return err
	}
	_, handler, err := api.New(db, queue, api.Options{
		Demo: demo, Origin: origin, EnrollmentToken: enrollment, WebDirectory: env("CHRONOS_WEB", "web/dist"), DemoFiles: allow, OpenAPI: spec.OpenAPI,
	})
	if err != nil {
		return err
	}
	server := &http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 100 * time.Second,
		WriteTimeout: 4 * time.Minute, IdleTimeout: 45 * time.Second, MaxHeaderBytes: 32 << 10}
	cert, tlsKey := os.Getenv("CHRONOS_TLS_CERT"), os.Getenv("CHRONOS_TLS_KEY")
	if (cert == "") != (tlsKey == "") {
		return errors.New("provide both TLS certificate and key")
	}
	host, _, _ := net.SplitHostPort(address)
	if strings.HasPrefix(origin, "https://") && !loopback(host) && cert == "" && os.Getenv("CHRONOS_TRUST_PRIVATE_PROXY") != "1" {
		return errors.New("HTTPS origin with a non-loopback listener requires direct TLS or explicit private proxy mode")
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	finished := make(chan error, 1)
	slog.Info("server listening", "address", address, "demo", demo, "worker", work)
	go func() {
		if cert != "" {
			finished <- server.ServeTLS(listener, cert, tlsKey)
			return
		}
		finished <- server.Serve(listener)
	}()
	select {
	case err := <-finished:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		shutdown, closeCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer closeCancel()
		return server.Shutdown(shutdown)
	}
	return nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
func loopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}
func validateNetwork(address, origin string, demo bool) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return errors.New("invalid CHRONOS_ADDR")
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("provide a complete CHRONOS_ORIGIN")
	}
	if demo && (!loopback(host) || !loopback(u.Hostname())) {
		return errors.New("demonstration requires a loopback listener and origin")
	}
	if u.Scheme == "http" && !loopback(u.Hostname()) {
		return errors.New("non-loopback origin requires HTTPS")
	}
	if u.Scheme == "http" && !loopback(host) && os.Getenv("CHRONOS_CONTAINER_LOOPBACK") != "1" {
		return errors.New("non-loopback listener requires HTTPS or explicit container loopback mapping")
	}
	return nil
}
func connect(ctx context.Context, dsn string) (*persistence.Store, error) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		db, err := persistence.Open(ctx, dsn)
		if err == nil {
			return db, nil
		}
		select {
		case <-ctx.Done():
			return nil, errors.New("PostgreSQL did not become ready")
		case <-ticker.C:
		}
	}
}
func ensureSigningKeys(privatePath, publicPath string) error {
	if _, err := os.Lstat(privatePath); err == nil {
		if _, err := integrity.LoadPublicKey(publicPath); err != nil {
			return fmt.Errorf("load trusted public key: %w", err)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return integrity.GenerateKeyPair(privatePath, publicPath)
}
func localToken(path string) (string, error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0o600)
	if err == nil {
		token := auth.RandomToken()
		if _, err := file.WriteString(token + "\n"); err != nil {
			_ = file.Close()
			_ = os.Remove(path)
			return "", err
		}
		return token, file.Close()
	}
	if !errors.Is(err, os.ErrExist) {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() != 65 {
		return "", errors.New("invalid private enrollment file")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(b[:64]), nil
}
