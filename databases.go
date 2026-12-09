package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/openvaultdb/ovdb/internal/cli"
	"github.com/openvaultdb/ovdb/internal/jsoncompat"
)

func newDatabasesCmd(app *cli.App) *cobra.Command {
	var url string
	cmd := &cobra.Command{
		Use:   "databases",
		Short: "List databases mounted on a running OpenVaultDB server",
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := fetchJSON(url + "/v1/databases")
			if err != nil {
				return err
			}
			out, _ := jsoncompat.MarshalIndent(body, "  ")
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(out))
			return nil
		},
	}
	cmd.Flags().StringVar(&url, "url", "http://"+DefaultAddr, "server base URL")
	create := newDatabasesCreateCmd()
	cmd.AddCommand(create)
	// Both use the local OVDB server unless --url or --addr asks for the
	// explicit remote-server compatibility path.
	app.DatabasesLocal(cmd, create)
	return cmd
}
