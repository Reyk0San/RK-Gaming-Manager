package main

import (
	"fmt"
	"os"

	"github.com/drzero42/nexorious/internal/services/xboxnetwork"
	"github.com/spf13/cobra"
)

func newXboxAccessCheck() *cobra.Command {
	return &cobra.Command{
		Use: "xbox-access-check", Short: "Check Microsoft device authorization and retail Xbox profile access for your own client ID",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			err := xboxnetwork.CheckProfileAccess(cmd.Context(), os.Getenv("RK_XBOX_CLIENT_ID"), func(code string) error {
				_, err := fmt.Fprintf(cmd.ErrOrStderr(), "Open https://microsoft.com/devicelogin and enter %s to authorize this access check.\n", code)
				return err
			})
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Xbox profile access verified.")
			return nil
		},
	}
}
