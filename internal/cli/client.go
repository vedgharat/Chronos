package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

type configuration struct {
	api         string
	workspace   string
	sessionFile string
}

type savedSession struct {
	Origin string `json:"origin"`
	Token  string `json:"token"`
}

type remote struct {
	base      *url.URL
	client    *http.Client
	token     string
	workspace string
}

func (c *configuration) remote(useToken bool) (*remote, error) {
	base, err := url.Parse(c.api)
	if err != nil || base.Host == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" || (base.Path != "" && base.Path != "/") {
		return nil, errors.New("provide a valid Chronos API origin")
	}
	ip := net.ParseIP(base.Hostname())
	if base.Scheme != "https" && (base.Scheme != "http" || (base.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()))) {
		return nil, errors.New("remote Chronos API connections require HTTPS")
	}
	base.Path = "/"
	r := &remote{base: base, client: &http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, workspace: c.workspace}
	if useToken {
		r.token = os.Getenv("CHRONOS_TOKEN")
		if r.token == "" {
			b, err := readPrivate(c.sessionFile, 256)
			if err == nil {
				var session savedSession
				if err := json.Unmarshal(b, &session); err != nil || session.Origin != r.origin() {
					return nil, errors.New("the saved session is for another origin or requires a new login")
				}
				r.token = session.Token
			}
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
		if len(r.token) != 64 {
			return nil, errors.New("sign in with chronos auth login or supply CHRONOS_TOKEN")
		}
	}
	return r, nil
}
func (r *remote) origin() string {
	return strings.ToLower(r.base.Scheme + "://" + r.base.Host)
}
func (r *remote) saveSession(path, token string) error {
	payload, err := json.Marshal(savedSession{Origin: r.origin(), Token: token})
	if err != nil {
		return err
	}
	return savePrivate(path, payload)
}
func readPrivate(path string, limit int64) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() > limit {
		return nil, errors.New("credential file must be a small private regular file")
	}
	return io.ReadAll(io.LimitReader(file, limit+1))
}
func savePrivate(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".chronos-session-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

type responseError struct {
	status  int
	message string
}

func (e *responseError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.status, e.message) }
func (r *remote) request(ctx context.Context, method, path string, params url.Values, body io.Reader, contentType, locator string) (*http.Response, error) {
	u := *r.base
	u.Path = "/api/v1" + path
	u.RawQuery = params.Encode()
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	if r.token != "" {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}
	if r.workspace != "" {
		req.Header.Set("X-Chronos-Workspace", r.workspace)
	}
	req.Header.Set("X-Chronos-CLI", "1")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if locator != "" {
		req.Header.Set("X-Chronos-Locator", locator)
	}
	res, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		defer res.Body.Close()
		var d struct {
			Detail string `json:"detail"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 8192)).Decode(&d)
		if d.Detail == "" {
			d.Detail = http.StatusText(res.StatusCode)
		}
		return nil, &responseError{res.StatusCode, d.Detail}
	}
	return res, nil
}
func (r *remote) json(ctx context.Context, method, path string, params url.Values, input, output any) (http.Header, error) {
	var reader io.Reader
	media := ""
	if input != nil {
		b, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(b)
		media = "application/json"
	}
	res, err := r.request(ctx, method, path, params, reader, media, "")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if output != nil {
		decoder := json.NewDecoder(io.LimitReader(res.Body, 64<<20))
		decoder.UseNumber()
		if err := decoder.Decode(output); err != nil {
			return nil, err
		}
	}
	return res.Header, nil
}

func (r *remote) file(ctx context.Context, path, destination string) error {
	res, err := r.request(ctx, http.MethodGet, path, nil, nil, "", "")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	file, err := os.CreateTemp(filepath.Dir(destination), ".chronos-download-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	hash := sha256.New()
	const maximum int64 = 4 << 30
	n, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(res.Body, maximum+1))
	if err != nil {
		return err
	}
	expected := res.Header.Get("X-Content-SHA256")
	if n > maximum || len(expected) != 64 || hex.EncodeToString(hash.Sum(nil)) != expected {
		return errors.New("download failed digest or size verification")
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Link(file.Name(), destination)
}
