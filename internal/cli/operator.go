package cli

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

func (c *configuration) healthCommand() *cobra.Command {
	return &cobra.Command{Use: "health", Short: "Check the server readiness endpoint", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			r, err := c.remote(false)
			if err != nil {
				return err
			}
			u := *r.base
			u.Path = "/readyz"
			req, err := http.NewRequestWithContext(cmd.Context(), http.MethodGet, u.String(), nil)
			if err != nil {
				return err
			}
			res, err := r.client.Do(req)
			if err != nil {
				return err
			}
			defer res.Body.Close()
			if res.StatusCode != http.StatusOK {
				return errors.New("server is unavailable")
			}
			return output(cmd, map[string]string{"status": "ready"})
		}}
}

func enrollmentTokenCommand() *cobra.Command {
	return &cobra.Command{Use: "enrollment-token", Short: "Read the private initial enrollment file as the local operator", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path := filepath.Join(env("CHRONOS_DATA", ".local/data"), "enrollment.token")
			data, err := readPrivate(path, 256)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(string(data)))
			return err
		}}
}
