package cli

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"
)

func printJSON(cmd *cobra.Command, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Fprintln(cmd.OutOrStdout(), string(data))
	return nil
}

func requireVMName(allowExtra bool) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		usage := muted("usage: " + cmd.CommandPath() + " <vm>")
		if len(args) == 0 {
			return fmt.Errorf("vm name is required\n  %s", usage)
		}
		if !allowExtra && len(args) > 1 {
			return fmt.Errorf("expected a single vm name, got %d\n  %s", len(args), usage)
		}
		return nil
	}
}

func requireTwoArgs(cmd *cobra.Command, args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("vm name and socket name are required\n  %s",
			muted("usage: "+cmd.CommandPath()+" <vm> <name>"))
	}
	return nil
}
