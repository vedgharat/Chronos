package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"chronos/fixtures"
	"chronos/internal/jobs"
	"chronos/internal/persistence"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"
)

func (c *configuration) ingestCommand() *cobra.Command {
	var file, directory string
	var async bool
	cmd := &cobra.Command{Use: "ingest", Short: "Submit local evidence files to Chronos", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if (file == "") == (directory == "") {
			return errors.New("choose exactly one of --file and --directory")
		}
		r, err := c.remote(true)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 20*time.Minute)
		defer cancel()
		paths := []string{file}
		if directory != "" {
			paths = nil
			err = filepath.WalkDir(directory, func(path string, e fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
					return nil
				}
				name := strings.ToLower(e.Name())
				if strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".json.gz") || strings.HasSuffix(name, ".gz") {
					paths = append(paths, path)
				}
				if len(paths) > 1000 {
					return errors.New("directory contains more than 1,000 evidence files")
				}
				return nil
			})
			if err != nil {
				return err
			}
		}
		if len(paths) == 0 {
			return errors.New("no evidence files found")
		}
		items := make([]persistence.Artifact, 0, len(paths))
		var failed bool
		for _, path := range paths {
			a, err := r.uploadFile(ctx, path, async)
			if err != nil {
				return err
			}
			if a.Status == "failed" || a.Status == "cancelled" {
				failed = true
			}
			items = append(items, a)
		}
		if err := output(cmd, items); err != nil {
			return err
		}
		if failed {
			return errors.New("one or more evidence imports failed")
		}
		return nil
	}}
	cmd.Flags().StringVar(&file, "file", "", "evidence file")
	cmd.Flags().StringVar(&directory, "directory", "", "directory of evidence files")
	cmd.Flags().BoolVar(&async, "async", false, "return when files are queued")
	return cmd
}
func (r *remote) uploadFile(ctx context.Context, path string, async bool) (persistence.Artifact, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return persistence.Artifact{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > jobs.MaxUpload {
		return persistence.Artifact{}, errors.New("evidence must be a regular file of at most 32 MiB")
	}
	return r.upload(ctx, filepath.Base(path), file, async)
}
func (r *remote) upload(ctx context.Context, name string, body io.Reader, async bool) (persistence.Artifact, error) {
	var a persistence.Artifact
	res, err := r.request(ctx, http.MethodPost, "/imports", nil, body, "application/octet-stream", name)
	if err != nil {
		return a, err
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&a)
	_ = res.Body.Close()
	if err != nil || async {
		return a, err
	}
	path := "/imports/" + a.ID
	err = wait(ctx, func() (bool, error) {
		_, err := r.json(ctx, http.MethodGet, path, nil, nil, &a)
		return a.Status != "queued", err
	})
	return a, err
}
func (c *configuration) demoCommand() *cobra.Command {
	base := &cobra.Command{Use: "demo", Short: "Import bundled synthetic cases through a loopback demo server"}
	var through string
	var repeat bool
	seed := &cobra.Command{Use: "seed", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		names := fixtures.Names()
		switch through {
		case "base":
			names = names[:2]
		case "late":
			names = names[:3]
		case "all":
		default:
			return errors.New("--through must be base, late, or all")
		}
		r, err := c.remote(false)
		if err != nil {
			return err
		}
		h, err := r.json(cmd.Context(), http.MethodPost, "/session/demo", nil, struct{}{}, nil)
		if err != nil {
			return err
		}
		r.token = h.Get("X-Chronos-Session")
		r.workspace = "demo"
		if len(r.token) != 64 {
			return errors.New("server did not issue a demonstration session")
		}
		if err := savePrivate(c.sessionFile, []byte(r.token+"\n")); err != nil {
			return err
		}
		var completed struct {
			Items []persistence.Artifact `json:"items"`
		}
		if _, err := r.json(cmd.Context(), http.MethodGet, "/imports", url.Values{"limit": []string{"200"}}, nil, &completed); err != nil {
			return err
		}
		seen := make(map[string]bool)
		for _, artifact := range completed.Items {
			if artifact.Status == "completed" {
				seen[artifact.Locator] = true
			}
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 3*time.Minute)
		defer cancel()
		items := make([]persistence.Artifact, 0, len(names))
		for _, name := range names {
			if seen[name] && !repeat {
				continue
			}
			b, err := fixtures.Files.ReadFile(name)
			if err != nil {
				return err
			}
			a, err := r.upload(ctx, name, bytes.NewReader(b), false)
			if err != nil {
				return err
			}
			if a.Status != "completed" {
				return errors.New("a synthetic import did not complete: " + name)
			}
			items = append(items, a)
		}
		return output(cmd, items)
	}}
	seed.Flags().StringVar(&through, "through", "all", "last scenario to load (base, late, all)")
	seed.Flags().BoolVar(&repeat, "repeat", false, "reimport fixture bytes through the normal import pipeline")
	base.AddCommand(seed)
	return base
}
