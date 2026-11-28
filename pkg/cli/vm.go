package cli

import (
	"encoding/json"
	"fmt"
	"net"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"voyager/pkg/cloudinit"
	"voyager/pkg/config"
	"voyager/pkg/network"
	"voyager/pkg/socket"
	"voyager/pkg/vm"
)

func newCreateCmd() *cobra.Command {
	var file string
	var noStart bool
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create (and boot) a VM from a YAML configuration",
		Example: `  voyager create -f examples/docker.yaml
  voyager create -f examples/docker.yaml --no-start`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if file == "" {
				return fmt.Errorf("--file (-f) is required")
			}
			cfg, err := config.Load(file)
			if err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			p := newProgress(out, "preparing "+hi(cfg.Name))
			p.Start()
			finished := false
			defer func() {
				if !finished {
					p.Fail("")
				}
			}()

			st, err := vm.Prepare(cfg, func(stage string, done, total int64) {
				p.Set(stage, fraction(done, total), bytesDetail(done, total))
			})
			if err != nil {
				return err
			}

			if noStart {
				finished = true
				p.Done("")
				fmt.Fprintf(out, "%s %s %s\n", ok("✓"), hi(st.Name), muted("created (not started)"))
				return nil
			}

			if st.Status != "Running" {
				p.Set("booting "+st.Name, -1, "")
				if st, err = vm.StartDaemon(cfg.Name); err != nil {
					return err
				}
			} else {
				p.Set(st.Name+" already running", -1, "")
			}

			netDef, err := network.FromConfig(cfg.Network)
			if err != nil {
				return err
			}
			if ip := cfg.Network.IP; ip != "" && ip != "dhcp" {
				st.IP = ip
				if err := vm.SaveState(st); err != nil {
					return err
				}
				p.Set("waiting for static address "+ip, -1, "")
				if err := waitForSSH(ip, cfg.SSH.Port, 3*time.Minute); err != nil {
					return withLogs(err, st.Name)
				}
			} else {
				p.Set("waiting for guest DHCP address on "+netDef.Subnet, -1, "")
				ip, err := network.WaitForIP(st.MAC, netDef.Subnet, 3*time.Minute)
				if err != nil {
					return withLogs(err, st.Name)
				}
				st.IP = ip
				if err := vm.SaveState(st); err != nil {
					return err
				}
				p.Set("waiting for ssh on "+ip, -1, "")
				if err := waitForSSH(ip, cfg.SSH.Port, 3*time.Minute); err != nil {
					return withLogs(err, st.Name)
				}
			}

			p.Done("")
			finished = true
			archLabel := config.NormalizeArch(cfg.Arch)
			if archLabel == "amd64" {
				archLabel = "amd64 (Rosetta 2)"
			}
			fmt.Fprintf(out, "%s %s %s\n", ok("✓"), hi(st.Name), ok("is ready"))
			fmt.Fprintf(out, "  %s %s\n", muted("arch   "), accent(archLabel))
			fmt.Fprintf(out, "  %s %s %s\n", muted("network"), accent(netDef.Name), muted("("+netDef.Bridge+" "+netDef.Subnet+")"))
			fmt.Fprintf(out, "  %s %s %s\n", muted("L2 IP  "), accent(st.IP), muted("("+st.MAC+")"))
			fmt.Fprintf(out, "  %s %s\n", muted("SSH    "), accent("voyager ssh "+st.Name))
			fmt.Fprintf(out, "  %s %d\n", muted("mounts "), len(cfg.Mounts))
			if len(cfg.Disks) > 0 {
				fmt.Fprintf(out, "  %s %d\n", muted("disks  "), len(cfg.Disks))
			}
			if len(cfg.Sockets) > 0 {
				for _, sc := range cfg.Sockets {
					_ = exposeSocket(st, sc)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "path to the VM YAML configuration")
	cmd.Flags().BoolVar(&noStart, "no-start", false, "create the VM without booting it")
	return cmd
}

func exposeSocket(st *vm.State, sc config.SocketConfig) error {
	if st == nil {
		return fmt.Errorf("vm state is nil")
	}
	target, err := sshTarget(st)
	if err != nil {
		return fmt.Errorf("cannot get ssh target: %w", err)
	}
	if _, err := socket.Add(st.Name, target, sc.Name, sc.Remote, sc.Local); err != nil {
		return fmt.Errorf("socket %q forwarding failed: %w", sc.Remote, err)
	}
	return nil
}

func newListCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List VMs",
		RunE: func(cmd *cobra.Command, args []string) error {
			states, err := vm.List()
			if err != nil {
				return err
			}
			if asJSON {
				data, err := json.MarshalIndent(states, "", "  ")
				if err != nil {
					return err
				}
				fmt.Println(string(data))
				return nil
			}
			if len(states) == 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", fail("error:"), colGray+muted("no VMs found; create one with: voyager create -f examples/docker.yaml"))
				return nil
			}
			fmt.Printf("%s %s %s %s %s %s %s %s %s\n",
				header("NAME", 16), header("STATUS", 10), header("ARCH", 8), header("IP", 16), header("NETWORK", 10),
				header("CPUS", 6), header("MEMORY", 8), header("DISK", 8), header("IMAGE", 16))
			for _, s := range states {
				ip := s.IP
				if ip == "" {
					ip = "-"
				}
				name := s.Config.Network.Name
				if name == "" {
					name = "default"
				}
				arch := config.NormalizeArch(s.Config.Arch)
				fmt.Printf("%s %s %-8s %s %-10s %-6d %-8s %-8s %s\n",
					pad(s.Name, 16, ansiBold), statusCell(s.Status, 10), arch, pad(ip, 16, colCyan), name,
					s.Config.CPUs, s.Config.Memory, s.Config.Disk, s.Config.Image)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output as JSON")
	return cmd
}

func newSSHCmd() *cobra.Command {
	var user string
	cmd := &cobra.Command{
		Use:   "ssh <name> [command...]",
		Short: "Open an SSH session into a running VM",
		Args:  requireVMName(true),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := runningVM(args[0])
			if err != nil {
				return err
			}
			ip, err := ensureIP(st)
			if err != nil {
				return err
			}
			privKey, _, err := cloudinit.EnsureSSHKeyPair()
			if err != nil {
				return err
			}
			login := st.Config.SSH.User
			if user != "" {
				login = user
			}
			sshArgs := []string{
				"-i", privKey,
				"-o", "StrictHostKeyChecking=no",
				"-o", "UserKnownHostsFile=/dev/null",
				"-o", "LogLevel=ERROR",
				"-o", "IdentitiesOnly=yes",
				"-p", fmt.Sprint(st.Config.SSH.Port),
				fmt.Sprintf("%s@%s", login, ip),
			}
			sshArgs = append(sshArgs, args[1:]...)
			c := exec.Command("ssh", sshArgs...)
			c.Stdin, c.Stdout, c.Stderr = cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()
			return c.Run()
		},
	}
	cmd.Flags().SetInterspersed(false)
	cmd.Flags().StringVar(&user, "user", "", "override the SSH user")
	return cmd
}

func newStartCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "start <name>",
		Short: "Start a stopped VM",
		Args:  requireVMName(false),
		RunE: func(_ *cobra.Command, args []string) error {
			if _, err := vm.LoadState(args[0]); err != nil {
				return err
			}
			st, err := vm.StartDaemon(args[0])
			if err != nil {
				return err
			}
			restoreSockets(st)
			fmt.Printf("%s %s %s\n", ok("✓"), hi(st.Name), muted(fmt.Sprintf("started (pid %d)", st.PID)))
			return nil
		},
	}
}

func restoreSockets(st *vm.State) {
	if st == nil {
		return
	}
	saved, _ := socket.List(st.Name)
	specs := make([]config.SocketConfig, 0, len(st.Config.Sockets)+len(saved))
	seen := make(map[string]bool)
	for _, sc := range st.Config.Sockets {
		name := sc.Name
		if name == "" {
			name = socket.DefaultName(sc.Remote)
		}
		seen[name] = true
		specs = append(specs, config.SocketConfig{Name: name, Remote: sc.Remote, Local: sc.Local})
	}
	for _, f := range saved {
		if seen[f.Name] {
			continue
		}
		seen[f.Name] = true
		specs = append(specs, config.SocketConfig{Name: f.Name, Remote: f.Remote, Local: f.Local})
	}
	if len(specs) == 0 {
		return
	}
	ip, err := ensureIP(st)
	if err != nil {
		return
	}
	if err := waitForSSH(ip, st.Config.SSH.Port, 2*time.Minute); err != nil {
		return
	}
	for _, sc := range specs {
		_ = exposeSocket(st, sc)
	}
}

func newStopCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stop <name>",
		Short: "Gracefully stop a VM",
		Args:  requireVMName(false),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := vm.Stop(args[0]); err != nil {
				return err
			}
			socket.Reap(args[0])
			fmt.Printf("%s %s %s\n", ok("✓"), hi(args[0]), muted("stopped"))
			return nil
		},
	}
}

func newDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "delete <name>",
		Aliases: []string{"rm"},
		Short:   "Delete a VM and its disk",
		Args:    requireVMName(false),
		RunE: func(_ *cobra.Command, args []string) error {
			socket.Destroy(args[0])
			if err := vm.Delete(args[0]); err != nil {
				return err
			}
			fmt.Printf("%s %s %s\n", ok("✓"), hi(args[0]), muted("deleted"))
			return nil
		},
	}
}

func runningVM(name string) (*vm.State, error) {
	st, err := vm.LoadState(name)
	if err != nil {
		return nil, err
	}
	if st.Status != "Running" {
		return nil, fmt.Errorf("vm %s is not running (voyager start %s)", name, name)
	}
	return st, nil
}

func ensureIP(st *vm.State) (string, error) {
	if st.IP != "" && !isStatic(st) {
		return st.IP, nil
	}
	if isStatic(st) {
		return st.Config.Network.IP, nil
	}
	netDef, err := network.FromConfig(st.Config.Network)
	if err != nil {
		return "", err
	}
	ip, err := network.WaitForIP(st.MAC, netDef.Subnet, 2*time.Minute)
	if err != nil {
		return "", err
	}
	st.IP = ip
	_ = vm.SaveState(st)
	return ip, nil
}

func isStatic(st *vm.State) bool {
	ip := st.Config.Network.IP
	return ip != "" && ip != "dhcp"
}

func waitForSSH(ip string, port int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	addr := net.JoinHostPort(ip, fmt.Sprint(port))
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		time.Sleep(2 * time.Second)
	}
	return fmt.Errorf("timeout waiting for ssh on %s", addr)
}

func withLogs(err error, name string) error {
	return fmt.Errorf("%w (logs: %s, %s)", err,
		filepath.Join(vm.Dir(name), "daemon.log"),
		filepath.Join(vm.Dir(name), "console.log"))
}
