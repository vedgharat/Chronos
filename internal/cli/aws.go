package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	awsprovider "chronos/internal/providers/aws"

	"github.com/spf13/cobra"
)

func (c *configuration) awsCommand() *cobra.Command {
	base := &cobra.Command{Use: "aws", Short: "Explicitly collect existing, authorized AWS evidence"}
	for _, name := range []string{"cloudtrail", "config-history"} {
		var scope awsprovider.Scope
		var from, to, destination, resourceType, resourceID string
		cmd := &cobra.Command{Use: name, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			if !scope.Enabled {
				return errors.New("AWS collection requires --enable-aws and may incur AWS charges")
			}
			if destination == "" {
				return errors.New("--output-directory is required")
			}
			begin, err := time.Parse(time.RFC3339Nano, from)
			if err != nil {
				return errors.New("--from requires an RFC 3339 timestamp")
			}
			end, err := time.Parse(time.RFC3339Nano, to)
			if err != nil {
				return errors.New("--to requires an RFC 3339 timestamp")
			}
			if name == "config-history" && (resourceType == "" || resourceID == "") {
				return errors.New("choose a resource type and ID")
			}
			if err := os.Mkdir(destination, 0o700); err != nil {
				return err
			}
			adapter, err := awsprovider.Open(cmd.Context(), scope)
			if err != nil {
				return err
			}
			index := 0
			emit := func(data []byte) error {
				index++
				f, err := os.OpenFile(filepath.Join(destination, fmt.Sprintf("%s-%03d.json", name, index)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
				if err != nil {
					return err
				}
				_, err = f.Write(data)
				return errors.Join(err, f.Close())
			}
			window := awsprovider.Window{From: begin, To: end}
			var result awsprovider.Result
			if name == "cloudtrail" {
				result, err = adapter.CloudTrail(cmd.Context(), window, emit)
			} else {
				result, err = adapter.ResourceHistory(cmd.Context(), window, resourceType, resourceID, emit)
			}
			if writeErr := output(cmd, result); writeErr != nil {
				return writeErr
			}
			return err
		}}
		cmd.Flags().BoolVar(&scope.Enabled, "enable-aws", false, "enable the optional AWS SDK adapter for this command")
		cmd.Flags().StringVar(&scope.Account, "account", "", "expected AWS account")
		cmd.Flags().StringVar(&scope.Region, "region", "", "AWS region")
		cmd.Flags().StringVar(&scope.RoleARN, "role-arn", "", "optional read-only role to assume")
		cmd.Flags().IntVar(&scope.MaxPages, "max-pages", 20, "maximum pages to collect")
		cmd.Flags().StringVar(&from, "from", "", "beginning of the evidence range")
		cmd.Flags().StringVar(&to, "to", "", "end of the evidence range")
		cmd.Flags().StringVar(&destination, "output-directory", "", "new directory for returned JSON pages")
		if name == "config-history" {
			cmd.Flags().StringVar(&resourceType, "resource-type", "", "AWS Config resource type")
			cmd.Flags().StringVar(&resourceID, "resource-id", "", "AWS Config resource identifier")
		}
		base.AddCommand(cmd)
	}
	return base
}
