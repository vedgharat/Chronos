package cli

import (
	"context"
	"errors"
	"net/http"
	"time"

	"chronos/internal/investigation"
	"chronos/internal/persistence"

	"github.com/spf13/cobra"
)

func (c *configuration) caseCommand() *cobra.Command {
	base := &cobra.Command{Use: "investigation", Short: "Manage and export forensic cases"}
	base.AddCommand(&cobra.Command{Use: "list", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return c.get(cmd, "/investigations", nil) }})
	var title, description, from string
	var resourceIDs, artifactIDs, recordIDs []string
	var opts selectionFlags
	create := &cobra.Command{Use: "create", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		sel, err := opts.selection()
		if err != nil {
			return err
		}
		input := investigation.Draft{Title: title, Status: "open", Data: investigation.Data{Description: description, Selection: sel,
			ResourceIDs: resourceIDs, ArtifactIDs: artifactIDs, RecordIDs: recordIDs}}
		if from != "" {
			t, err := time.Parse(time.RFC3339Nano, from)
			if err != nil {
				return errors.New("--from requires an RFC 3339 timestamp")
			}
			input.From = &t
		}
		r, err := c.remote(true)
		if err != nil {
			return err
		}
		var result investigation.Case
		if _, err := r.json(cmd.Context(), http.MethodPost, "/investigations", nil, input, &result); err != nil {
			return err
		}
		return output(cmd, result)
	}}
	opts.bind(create, "at", "")
	create.Flags().StringVar(&title, "title", "", "case title")
	create.Flags().StringVar(&description, "description", "", "case description")
	create.Flags().StringVar(&from, "from", "", "beginning of the case timeline")
	create.Flags().StringSliceVar(&resourceIDs, "resource", nil, "selected resource IDs")
	create.Flags().StringSliceVar(&artifactIDs, "artifact", nil, "selected evidence IDs")
	create.Flags().StringSliceVar(&recordIDs, "record", nil, "selected event IDs")
	base.AddCommand(create)

	var id, destination string
	var async bool
	export := &cobra.Command{Use: "export", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if !validID(id) {
			return errors.New("valid --id required")
		}
		r, err := c.remote(true)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 6*time.Minute)
		defer cancel()
		var e persistence.Export
		if _, err := r.json(ctx, http.MethodPost, "/investigations/"+id+"/exports", nil, struct{}{}, &e); err != nil {
			return err
		}
		if async {
			return output(cmd, e)
		}
		path := "/exports/" + e.ID
		if err := wait(ctx, func() (bool, error) {
			_, err := r.json(ctx, http.MethodGet, path, nil, nil, &e)
			return e.Status != "queued", err
		}); err != nil {
			return err
		}
		if e.Status != "completed" {
			return errors.New(e.Error)
		}
		if destination == "" {
			destination = "chronos-" + e.ID + ".tar"
		}
		if err := r.file(ctx, path+"/bundle", destination); err != nil {
			return err
		}
		return output(cmd, struct {
			persistence.Export
			Path string `json:"path"`
		}{e, destination})
	}}
	export.Flags().StringVar(&id, "id", "", "investigation ID")
	export.Flags().StringVar(&destination, "output", "", "new archive path")
	export.Flags().BoolVar(&async, "async", false, "return once export is queued")
	base.AddCommand(export)

	var bundlePath string
	download := &cobra.Command{Use: "download EXPORT_ID", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if !validID(args[0]) || bundlePath == "" {
			return errors.New("valid export ID and --output are required")
		}
		r, err := c.remote(true)
		if err != nil {
			return err
		}
		return r.file(cmd.Context(), "/exports/"+args[0]+"/bundle", bundlePath)
	}}
	download.Flags().StringVar(&bundlePath, "output", "", "new archive path")
	base.AddCommand(download)
	return base
}
