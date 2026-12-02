// Package cli implements the remote investigator client and standalone verifier.
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"chronos/internal/domain"
	"chronos/internal/integrity"
	"chronos/internal/jobs"

	"github.com/spf13/cobra"
)

func Command() *cobra.Command {
	c := &configuration{}
	root := &cobra.Command{Use: "chronos", Short: "Cloud Forensics Time Machine", Version: jobs.Version, SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().StringVar(&c.api, "api", env("CHRONOS_API", "http://127.0.0.1:8080"), "Chronos origin")
	root.PersistentFlags().StringVar(&c.workspace, "workspace", os.Getenv("CHRONOS_WORKSPACE"), "workspace identifier")
	root.PersistentFlags().StringVar(&c.sessionFile, "session-file", env("CHRONOS_SESSION_FILE", ".local/client-session"), "private session file")
	root.AddCommand(c.authCommand(), c.ingestCommand(), c.stateCommand(), c.diffCommand(),
		c.resourceCommand(), c.caseCommand(), c.demoCommand(), c.importCommand(), c.awsCommand(), verifyCommand(), c.healthCommand(), enrollmentTokenCommand())
	return root
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
func output(cmd *cobra.Command, data any) error {
	e := json.NewEncoder(cmd.OutOrStdout())
	e.SetIndent("", "  ")
	return e.Encode(data)
}

func (c *configuration) authCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "auth", Short: "Manage a local API session"}
	for _, name := range []string{"login", "enroll"} {
		var username, tokenFile string
		sign := &cobra.Command{Use: name, Args: cobra.NoArgs, Short: "Read a password from standard input and store a local API session",
			RunE: func(cmd *cobra.Command, _ []string) error {
				if username == "" {
					return errors.New("--name is required")
				}
				reader := bufio.NewReader(io.LimitReader(cmd.InOrStdin(), 256))
				pw, err := reader.ReadString('\n')
				if err != nil && !errors.Is(err, io.EOF) {
					return err
				}
				pw = strings.TrimRight(pw, "\r\n")
				if len(pw) == 0 || len(pw) > 128 {
					return errors.New("provide the password on standard input")
				}
				r, err := c.remote(false)
				if err != nil {
					return err
				}
				fields := map[string]string{"name": username, "password": pw}
				path := "/session"
				if name == "enroll" {
					path += "/enroll"
					if tokenFile == "" {
						return errors.New("--enrollment-file is required")
					}
					data, err := readPrivate(tokenFile, 256)
					if err != nil {
						return err
					}
					fields["token"] = strings.TrimSpace(string(data))
				}
				var identity map[string]any
				headers, err := r.json(cmd.Context(), http.MethodPost, path, nil, fields, &identity)
				if err != nil {
					return err
				}
				token := headers.Get("X-Chronos-Session")
				if len(token) != 64 {
					return errors.New("server did not issue a CLI session")
				}
				if err := savePrivate(c.sessionFile, []byte(token+"\n")); err != nil {
					return err
				}
				delete(identity, "csrf")
				return output(cmd, identity)
			}}
		sign.Flags().StringVar(&username, "name", "", "local username")
		if name == "enroll" {
			sign.Flags().StringVar(&tokenFile, "enrollment-file", "", "initial private enrollment file")
		}
		cmd.AddCommand(sign)
	}
	cmd.AddCommand(&cobra.Command{Use: "logout", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		r, err := c.remote(true)
		if err != nil {
			return err
		}
		_, err = r.json(cmd.Context(), http.MethodDelete, "/session", nil, nil, nil)
		if err != nil {
			return err
		}
		if os.Getenv("CHRONOS_TOKEN") == "" {
			if err := os.Remove(c.sessionFile); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		return output(cmd, map[string]string{"status": "signed_out"})
	}})
	return cmd
}

type selectionFlags struct {
	At, KnownAt, Account, Region, Type string
	Revision                           int64
}

func (s *selectionFlags) bind(cmd *cobra.Command, atFlag, prefix string) {
	f := cmd.Flags()
	f.StringVar(&s.At, atFlag, "", "observation time in RFC 3339")
	f.StringVar(&s.KnownAt, prefix+"known-at", "", "earlier wall-clock knowledge cutoff in RFC 3339")
	f.Int64Var(&s.Revision, prefix+"revision", -1, "explicit knowledge revision")
	if prefix == "" {
		f.StringVar(&s.Account, "account", "", "account scope")
		f.StringVar(&s.Region, "region", "", "region scope")
		f.StringVar(&s.Type, "type", "", "resource type scope")
	}
}
func (s selectionFlags) values() url.Values {
	v := url.Values{}
	for k, p := range map[string]string{"at": s.At, "knownAt": s.KnownAt, "account": s.Account, "region": s.Region, "type": s.Type} {
		if p != "" {
			v.Set(k, p)
		}
	}
	if s.Revision != -1 {
		v.Set("revision", strconv.FormatInt(s.Revision, 10))
	}
	return v
}
func (s selectionFlags) selection() (domain.Selection, error) {
	sel := domain.Selection{At: time.Now().UTC(), Scope: domain.Scope{Account: s.Account, Region: s.Region, Type: s.Type}}
	if s.At != "" {
		t, err := time.Parse(time.RFC3339Nano, s.At)
		if err != nil {
			return sel, errors.New("choose an observation time in RFC 3339")
		}
		sel.At = t
	}
	if s.KnownAt != "" {
		t, err := time.Parse(time.RFC3339Nano, s.KnownAt)
		if err != nil {
			return sel, errors.New("choose a knowledge time in RFC 3339")
		}
		sel.KnownAt = &t
	}
	if s.Revision != -1 {
		sel.Revision = &s.Revision
	}
	return sel, nil
}
func (c *configuration) get(cmd *cobra.Command, path string, params url.Values) error {
	r, err := c.remote(true)
	if err != nil {
		return err
	}
	var body any
	if _, err := r.json(cmd.Context(), http.MethodGet, path, params, nil, &body); err != nil {
		return err
	}
	return output(cmd, body)
}
func (c *configuration) stateCommand() *cobra.Command {
	var opts selectionFlags
	var cursor string
	var limit int
	cmd := &cobra.Command{Use: "state", Short: "Read historical infrastructure state", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		p := opts.values()
		p.Set("limit", strconv.Itoa(limit))
		if cursor != "" {
			p.Set("cursor", cursor)
		}
		return c.get(cmd, "/state", p)
	}}
	opts.bind(cmd, "at", "")
	cmd.Flags().StringVar(&cursor, "cursor", "", "state page cursor")
	cmd.Flags().IntVar(&limit, "limit", 100, "resources per page")
	return cmd
}
func (c *configuration) diffCommand() *cobra.Command {
	var before, after selectionFlags
	var scope domain.Scope
	cmd := &cobra.Command{Use: "diff", Short: "Compare two observation and knowledge selections", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if before.At == "" || after.At == "" {
			return errors.New("--from and --to are required")
		}
		b, err := before.selection()
		if err != nil {
			return err
		}
		a, err := after.selection()
		if err != nil {
			return err
		}
		b.Scope, a.Scope = scope, scope
		r, err := c.remote(true)
		if err != nil {
			return err
		}
		var body any
		if _, err := r.json(cmd.Context(), http.MethodPost, "/comparisons", nil, map[string]domain.Selection{"before": b, "after": a}, &body); err != nil {
			return err
		}
		return output(cmd, body)
	}}
	before.bind(cmd, "from", "from-")
	after.bind(cmd, "to", "to-")
	cmd.Flags().StringVar(&scope.Account, "account", "", "account scope")
	cmd.Flags().StringVar(&scope.Region, "region", "", "region scope")
	cmd.Flags().StringVar(&scope.Type, "type", "", "resource type scope")
	return cmd
}
func (c *configuration) resourceCommand() *cobra.Command {
	base := &cobra.Command{Use: "resource", Short: "Inspect resource observations"}
	var id string
	var opts selectionFlags
	cmd := &cobra.Command{Use: "history", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if !validID(id) {
			return errors.New("valid --id required")
		}
		return c.get(cmd, "/resources/"+id+"/history", opts.values())
	}}
	opts.bind(cmd, "at", "")
	cmd.Flags().StringVar(&id, "id", "", "resource identifier")
	base.AddCommand(cmd)
	return base
}
func (c *configuration) importCommand() *cobra.Command {
	base := &cobra.Command{Use: "imports", Short: "Inspect and cancel imports"}
	base.AddCommand(&cobra.Command{Use: "list", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return c.get(cmd, "/imports", nil) }})
	base.AddCommand(&cobra.Command{Use: "status ID", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if !validID(args[0]) {
			return errors.New("invalid import identifier")
		}
		return c.get(cmd, "/imports/"+args[0], nil)
	}})
	base.AddCommand(&cobra.Command{Use: "cancel ID", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if !validID(args[0]) {
			return errors.New("invalid import identifier")
		}
		r, err := c.remote(true)
		if err != nil {
			return err
		}
		_, err = r.json(cmd.Context(), http.MethodDelete, "/imports/"+args[0], nil, nil, nil)
		return err
	}})
	return base
}

func validID(s string) bool {
	if len(s) != 32 && len(s) != 64 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func verifyCommand() *cobra.Command {
	var keyFile string
	cmd := &cobra.Command{Use: "verify BUNDLE", Short: "Verify a signed archive or directory offline", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if keyFile == "" {
			return fmt.Errorf("%w: --public-key is required", integrity.ErrTrust)
		}
		key, err := integrity.LoadPublicKey(keyFile)
		if err != nil {
			return fmt.Errorf("%w: %v", integrity.ErrTrust, err)
		}
		result, err := integrity.VerifyPath(cmd.Context(), args[0], key)
		if err != nil {
			_ = output(cmd, map[string]any{"valid": false, "error": err.Error()})
			return err
		}
		return output(cmd, result)
	}}
	cmd.Flags().StringVar(&keyFile, "public-key", "", "independently trusted Ed25519 public key (PEM)")
	return cmd
}

func wait(ctx context.Context, check func() (bool, error)) error {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		done, err := check()
		if done || err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
