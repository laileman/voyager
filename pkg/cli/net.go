package cli

import (
	"fmt"
	"net"

	"github.com/spf13/cobra"

	"voyager/pkg/network"
)

func newNetCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "net",
		Short: "Manage layer-2 networks shared with the MacBook",
		Long: `Manage layer-2 networks.

macOS vmnet exposes layer-2 segments (bridge100, bridge101, …) with NAT to the
public internet. Each voyager network definition binds its own bridge and pins
the static-address window that its VMs may use.`,
	}
	cmd.AddCommand(newNetApplyCmd(), newNetListCmd(), newNetGetCmd(), newNetDeleteCmd())
	return cmd
}

func newNetApplyCmd() *cobra.Command {
	var file string
	var force bool
	cmd := &cobra.Command{
		Use:   "apply",
		Short: "Reconcile (create, update, delete) networks from a YAML file",
		Example: `  voyager net apply -f examples/net.yaml`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if file == "" {
				return fmt.Errorf("--file (-f) is required")
			}
			if _, err := network.EnsureDefault(); err != nil {
				return err
			}
			actions, err := network.ApplyFile(file, func(name string) error {
				if force {
					return nil
				}
				users, err := usedByVMs(name)
				if err != nil {
					return err
				}
				if len(users) > 0 {
					return fmt.Errorf("network %s is still used by VMs: %v", name, users)
				}
				return nil
			})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			for _, a := range actions {
				n := a.Network
				if a.Action == "deleted" {
					fmt.Fprintf(out, "%s %s %s\n", ok("✓"), hi("network "+a.Name), muted("deleted"))
					continue
				}
				fmt.Fprintf(out, "%s %s %s\n", ok("✓"), hi("network "+n.Name),
					muted(fmt.Sprintf("%s (bridge %s, subnet %s, gateway %s, static range %s-%s)",
						a.Action, n.Bridge, n.Subnet, n.Gateway, n.RangeFrom, n.RangeTo)))
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "path to the network YAML configuration")
	cmd.Flags().BoolVar(&force, "force", false, "delete removed networks even if referenced by VMs")
	return cmd
}

func newNetListCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List networks",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := network.EnsureDefault(); err != nil {
				return err
			}
			nets, err := network.List()
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(cmd, nets)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s %s %s %s %s %s %s\n",
				header("NAME", 12), header("MODE", 10), header("SUBNET", 18), header("GATEWAY", 16),
				header("STATIC RANGE", 30), header("BRIDGE", 20), header("VMS", 4))
			for _, n := range nets {
				users, _ := usedByVMs(n.Name)
				state := "up"
				if _, err := net.InterfaceByName(n.Bridge); err != nil {
					state = "down"
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s %-10s %s %s %s %s %d\n",
					pad(n.Name, 12, ansiBold), n.Mode,
					pad(n.Subnet, 18, colCyan), pad(n.Gateway, 16, colCyan),
					pad(n.RangeFrom+"-"+n.RangeTo, 30, colGray),
					pad(n.Bridge+" ("+state+")", 20, statusColor(state)), len(users))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output as JSON")
	return cmd
}

func newNetGetCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "get <name>",
		Short: "Show a single network",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := network.Get(args[0])
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(cmd, n)
			}
			users, _ := usedByVMs(n.Name)
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "%s %s\n", muted("name        "), hi(n.Name))
			fmt.Fprintf(out, "%s %s\n", muted("mode        "), n.Mode)
			fmt.Fprintf(out, "%s %s\n", muted("subnet      "), accent(n.Subnet))
			fmt.Fprintf(out, "%s %s\n", muted("gateway     "), accent(n.Gateway))
			fmt.Fprintf(out, "%s %s %s\n", muted("static range"), accent(n.RangeFrom+"-"+n.RangeTo),
				muted(fmt.Sprintf("(%d addresses)", n.RangeSize())))
			fmt.Fprintf(out, "%s %s\n", muted("bridge      "), n.Bridge)
			fmt.Fprintf(out, "%s %v\n", muted("vms         "), users)
			fmt.Fprintf(out, "%s %s\n", muted("created     "), muted(n.CreatedAt.Format("2006-01-02 15:04:05")))
			fmt.Fprintf(out, "%s %s\n", muted("updated     "), muted(n.UpdatedAt.Format("2006-01-02 15:04:05")))
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output as JSON")
	return cmd
}

func newNetDeleteCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:     "delete <name>",
		Aliases: []string{"rm"},
		Short:   "Delete a network definition",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if name == "default" {
				return fmt.Errorf("the built-in default network cannot be deleted")
			}
			users, err := usedByVMs(name)
			if err != nil {
				return err
			}
			if len(users) > 0 && !force {
				return fmt.Errorf("network %s is still used by VMs: %v (pass --force to delete anyway)", name, users)
			}
			if err := network.Delete(name); err != nil {
				return err
			}
			fmt.Printf("%s %s %s\n", ok("✓"), hi("network "+name), muted("deleted"))
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "delete even if the network is in use")
	return cmd
}
