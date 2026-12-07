package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/drzero42/nexorious/internal/services/xboxnetwork"
	"github.com/spf13/cobra"
)

func newXboxAccessCheck() *cobra.Command {
	var full, diagnose bool
	command := &cobra.Command{
		Use: "xbox-access-check", Short: "Check Microsoft device authorization and retail Xbox profile access for your own client ID",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if diagnose {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(xboxnetwork.DiagnoseNetwork(cmd.Context()))
			}
			show := func(code string) error {
				_, err := fmt.Fprintf(cmd.ErrOrStderr(), "Open https://microsoft.com/devicelogin and enter %s to authorize this access check.\n", code)
				return err
			}
			if full {
				report, err := xboxnetwork.Qualify(cmd.Context(), os.Getenv("RK_XBOX_CLIENT_ID"), show)
				if writeErr := json.NewEncoder(cmd.OutOrStdout()).Encode(report); writeErr != nil {
					return writeErr
				}
				return err
			}
			err := xboxnetwork.CheckProfileAccess(cmd.Context(), os.Getenv("RK_XBOX_CLIENT_ID"), show)
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Xbox profile access verified.")
			return nil
		},
	}
	command.Flags().BoolVar(&full, "full", false, "Probe delegated services and write an anonymized JSON report to stdout")
	command.Flags().BoolVar(&diagnose, "diagnose-network", false, "Check DNS, TCP, TLS and Microsoft HTTP reachability without signing in")
	command.MarkFlagsMutuallyExclusive("diagnose-network", "full")
	return command
}
