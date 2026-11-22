package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"voyager/pkg/cloudinit"
	"voyager/pkg/socket"
	"voyager/pkg/vm"
)

func newSocketCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "socket",
		Aliases: []string{"sockets"},
		Short:   "Forward guest unix sockets (docker, containerd, …) to the Mac",
		Long: `Expose unix sockets running inside a VM as local sockets on the Mac.

Any guest socket can be forwarded — e.g. /var/run/docker.sock,
/run/containerd/containerd.sock, /run/podman/podman.sock — so tools on the Mac
(docker, nerdctl, curl --unix-socket, IDEs) talk straight to the daemon in the
VM. Each forward is bridged over SSH stream-local forwarding and tracked as a
list entry; a VM may forward many sockets at once.`,
	}
	cmd.AddCommand(
		newSocketListCmd(),
		newSocketGetCmd(),
		newSocketAddCmd(),
		newSocketUpdateCmd(),
		newSocketDeleteCmd(),
	)
	return cmd
}

func newSocketListCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:     "list [vm]",
		Aliases: []string{"ls"},
		Short:   "List socket forwards",
		RunE: func(cmd *cobra.Command, args []string) error {
			vmName := ""
			if len(args) > 0 {
				vmName = args[0]
			}
			fwds, err := socket.List(vmName)
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(cmd, fwds)
			}
			if len(fwds) == 0 {
				fmt.Println(muted("no socket forwards; add one with: ") +
					accent("voyager socket add <vm> --remote /var/run/docker.sock"))
				return nil
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "%s %s %s %s %s %s\n",
				header("VM", 16), header("NAME", 12), header("PID", 8), header("STATE", 10),
				header("REMOTE", 34), header("LOCAL", 0))
			for _, f := range fwds {
				state := "gone"
				if f.Alive() {
					state = "live"
				}
				fmt.Fprintf(out, "%s %s %-8d %s %s %s\n",
					pad(f.VM, 16, ansiBold), pad(f.Name, 12, colPurple), f.PID,
					pad(state, 10, statusColor(state)), pad(f.Remote, 34, colGray), accent(f.Local))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output as JSON")
	return cmd
}

func newSocketGetCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "get <vm> <name>",
		Short: "Show a single socket forward",
		Args:  requireTwoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			f, err := socket.Get(args[0], args[1])
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(cmd, f)
			}
			out := cmd.OutOrStdout()
			state := "gone"
			if f.Alive() {
				state = "live"
			}
			fmt.Fprintf(out, "%s %s\n", muted("vm    "), hi(f.VM))
			fmt.Fprintf(out, "%s %s\n", muted("name  "), purple(f.Name))
			fmt.Fprintf(out, "%s %s\n", muted("local "), accent(f.Local))
			fmt.Fprintf(out, "%s %s\n", muted("remote"), accent(f.Remote))
			fmt.Fprintf(out, "%s %d\n", muted("pid   "), f.PID)
			fmt.Fprintf(out, "%s %s\n", muted("state "), paint(statusColor(state), state))
			fmt.Fprintf(out, "%s %s\n", muted("since "), muted(f.Since.Format("2006-01-02 15:04:05")))
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output as JSON")
	return cmd
}

func newSocketAddCmd() *cobra.Command {
	var name, remote, local string
	cmd := &cobra.Command{
		Use:   "add <vm>",
		Short: "Forward a guest socket to the Mac",
		Args:  requireVMName(false),
		Example: `  voyager socket add dockerd --remote /var/run/docker.sock
  voyager socket add dockerd --name ctr --remote /run/containerd/containerd.sock`,
		RunE: func(_ *cobra.Command, args []string) error {
			vmName := args[0]
			st, err := runningVM(vmName)
			if err != nil {
				return err
			}
			target, err := sshTarget(st)
			if err != nil {
				return err
			}
			if remote == "" {
				return fmt.Errorf("--remote is required (path of the socket inside the guest)")
			}
			if err := socket.RemoteExists(target, remote); err != nil {
				return err
			}
			f, err := socket.Add(vmName, target, name, remote, local)
			if err != nil {
				return err
			}
			fmt.Printf("%s %s %s\n", ok("✓"), hi("socket "+f.Name), muted("forwarded for "+f.VM))
			fmt.Printf("  %s %s\n", muted("local "), accent(f.Local))
			fmt.Printf("  %s %s\n", muted("remote"), accent(f.Remote))
			fmt.Printf("  %s %s\n", muted("url   "), accent(f.URL()))
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "forward name (default: derived from the remote path)")
	cmd.Flags().StringVar(&remote, "remote", "", "socket path inside the guest (required)")
	cmd.Flags().StringVar(&local, "local", "", "host socket path (default "+socket.DefaultLocal("<vm>", "<name>")+")")
	return cmd
}

func newSocketUpdateCmd() *cobra.Command {
	var remote, local string
	cmd := &cobra.Command{
		Use:   "update <vm> <name>",
		Short: "Re-point an existing socket forward",
		Args:  requireTwoArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			vmName, fname := args[0], args[1]
			if remote == "" && local == "" {
				return fmt.Errorf("nothing to update: pass --remote and/or --local")
			}
			st, err := runningVM(vmName)
			if err != nil {
				return err
			}
			target, err := sshTarget(st)
			if err != nil {
				return err
			}
			if remote != "" {
				if err := socket.RemoteExists(target, remote); err != nil {
					return err
				}
			}
			f, err := socket.Update(vmName, fname, target, remote, local)
			if err != nil {
				return err
			}
			fmt.Printf("%s %s %s\n", ok("✓"), hi("socket "+f.Name), muted("updated for "+f.VM))
			fmt.Printf("  %s %s\n", muted("local "), accent(f.Local))
			fmt.Printf("  %s %s\n", muted("remote"), accent(f.Remote))
			return nil
		},
	}
	cmd.Flags().StringVar(&remote, "remote", "", "new guest socket path")
	cmd.Flags().StringVar(&local, "local", "", "new host socket path")
	return cmd
}

func newSocketDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "delete <vm> <name>",
		Aliases: []string{"rm"},
		Short:   "Stop a socket forward",
		Args:    requireTwoArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			if err := socket.Remove(args[0], args[1]); err != nil {
				return err
			}
			fmt.Printf("%s %s %s\n", ok("✓"), hi("socket "+args[1]), muted("removed from "+args[0]))
			return nil
		},
	}
}

func sshTarget(st *vm.State) (socket.SSHTarget, error) {
	ip, err := ensureIP(st)
	if err != nil {
		return socket.SSHTarget{}, err
	}
	key, _, err := cloudinit.EnsureSSHKeyPair()
	if err != nil {
		return socket.SSHTarget{}, err
	}
	return socket.SSHTarget{
		IP:      ip,
		User:    st.Config.SSH.User,
		Port:    st.Config.SSH.Port,
		KeyPath: key,
	}, nil
}
