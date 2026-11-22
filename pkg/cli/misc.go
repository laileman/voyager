package cli

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/spf13/cobra"

	"voyager/pkg/config"
	"voyager/pkg/image"
	"voyager/pkg/network"
	"voyager/pkg/socket"
	"voyager/pkg/vm"
)

func newImagesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "images",
		Short: "List available OrbStack-style distro templates",
		RunE: func(_ *cobra.Command, _ []string) error {
			aliases := make([]string, 0, len(image.Registry))
			for k := range image.Registry {
				aliases = append(aliases, k)
			}
			sort.Strings(aliases)
			fmt.Printf("%s %s %s %s\n",
				header("TEMPLATE", 18), header("ARCH", 8), header("RELEASE", 20), header("DESCRIPTION", 0))
			for _, a := range aliases {
				t := image.Registry[a]
				fmt.Printf("%s %-8s %-20s %s\n",
					pad(t.Alias, 18, ansiBold), t.Arch, t.Release, t.Description)
			}
			return nil
		},
	}
}

func newValidateCmd() *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Validate a VM YAML configuration",
		RunE: func(_ *cobra.Command, _ []string) error {
			if file == "" {
				return fmt.Errorf("--file (-f) is required")
			}
			return validateFile(file)
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "path to the VM YAML configuration")
	return cmd
}

func validateFile(file string) error {
	cfg, err := config.Load(file)
	if err != nil {
		return err
	}
	if _, err := image.Resolve(cfg.Image); err != nil {
		return err
	}
	netDef, err := network.FromConfig(cfg.Network)
	if err != nil {
		return err
	}
	netState := "exists"
	if _, err := network.Get(netDef.Name); err != nil {
		netState = "missing (voyager net apply -f examples/net.yaml)"
	}
	mem, err := config.ParseBytes(cfg.Memory)
	if err != nil {
		return err
	}
	disk, err := config.ParseBytes(cfg.Disk)
	if err != nil {
		return err
	}
	sockets := make([]string, 0, len(cfg.Sockets))
	for _, s := range cfg.Sockets {
		name := s.Name
		if name == "" {
			name = socket.DefaultName(s.Remote)
		}
		local := s.Local
		if local == "" {
			local = socket.DefaultLocal(cfg.Name, name)
		}
		sockets = append(sockets, fmt.Sprintf("%s: %s -> %s", name, local, s.Remote))
	}
	disks := make([]string, 0, len(cfg.Disks))
	for _, d := range cfg.Disks {
		disks = append(disks, fmt.Sprintf("%s: %s", d.Name, d.Size))
	}
	outMap := map[string]any{
		"name":    cfg.Name,
		"image":   cfg.Image,
		"cpus":    cfg.CPUs,
		"memory":  fmt.Sprintf("%d MiB", mem/(1024*1024)),
		"disk":    fmt.Sprintf("%d GiB", disk/(1024*1024*1024)),
		"disks":   disks,
		"network": netDef.Name,
		"ip":      cfg.Network.IP,
		"net":     netState,
		"mounts":  len(cfg.Mounts),
		"ssh":     fmt.Sprintf("%s:%d", cfg.SSH.User, cfg.SSH.Port),
		"sockets": sockets,
	}
	data, err := json.MarshalIndent(outMap, "", "  ")
	if err != nil {
		return err
	}
	fmt.Printf("%s %s\n", ok("OK"), string(data))
	return nil
}

func usedByVMs(netName string) ([]string, error) {
	states, err := vm.List()
	if err != nil {
		return nil, err
	}
	var names []string
	for _, s := range states {
		name := s.Config.Network.Name
		if name == "" {
			name = "default"
		}
		if name == netName {
			names = append(names, s.Name)
		}
	}
	sort.Strings(names)
	return names, nil
}
