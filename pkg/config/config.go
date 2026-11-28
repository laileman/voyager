package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type VMConfig struct {
	Name      string          `yaml:"name" json:"name"`
	Arch      string          `yaml:"arch,omitempty" json:"arch,omitempty"`
	Image     string          `yaml:"image" json:"image"`
	Kernel    KernelConfig    `yaml:"kernel,omitempty" json:"kernel,omitempty"`
	CPUs      uint            `yaml:"cpus" json:"cpus"`
	Memory    string          `yaml:"memory" json:"memory"`
	Disk      string          `yaml:"disk" json:"disk"`
	Disks     []DiskConfig    `yaml:"disks" json:"disks"`
	Network   NetworkConfig   `yaml:"network" json:"network"`
	Mounts    []MountConfig   `yaml:"mounts" json:"mounts"`
	SSH       SSHConfig       `yaml:"ssh" json:"ssh"`
	Sockets   []SocketConfig  `yaml:"sockets" json:"sockets"`
	CloudInit CloudInitConfig `yaml:"cloud_init" json:"cloud_init"`
}

// KernelConfig configures an optional custom Linux kernel (and optional initrd /
// cmdline) to boot the VM instead of the guest disk's default EFI bootloader.
// In YAML it accepts either a scalar string (URL, local path, or kernel alias)
// or a mapping with path/url, initrd, and cmdline fields.
type KernelConfig struct {
	Arch    string `yaml:"arch,omitempty" json:"arch,omitempty"`
	Source  string `yaml:"path,omitempty" json:"path,omitempty"`
	URL     string `yaml:"url,omitempty" json:"url,omitempty"`
	Initrd  string `yaml:"initrd,omitempty" json:"initrd,omitempty"`
	Cmdline string `yaml:"cmdline,omitempty" json:"cmdline,omitempty"`
}

func (k *KernelConfig) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		k.Source = strings.TrimSpace(value.Value)
		return nil
	}
	type rawKernel struct {
		Arch    string `yaml:"arch"`
		Path    string `yaml:"path"`
		URL     string `yaml:"url"`
		Source  string `yaml:"source"`
		Initrd  string `yaml:"initrd"`
		Cmdline string `yaml:"cmdline"`
	}
	var rk rawKernel
	if err := value.Decode(&rk); err != nil {
		return err
	}
	src := strings.TrimSpace(rk.Path)
	if src == "" {
		src = strings.TrimSpace(rk.URL)
	}
	if src == "" {
		src = strings.TrimSpace(rk.Source)
	}
	if strings.TrimSpace(rk.Arch) != "" {
		k.Arch = NormalizeArch(rk.Arch)
	}
	k.Source = src
	k.URL = strings.TrimSpace(rk.URL)
	k.Initrd = strings.TrimSpace(rk.Initrd)
	k.Cmdline = strings.TrimSpace(rk.Cmdline)
	return nil
}

func (k KernelConfig) Ref() string {
	if strings.TrimSpace(k.Source) != "" {
		return strings.TrimSpace(k.Source)
	}
	return strings.TrimSpace(k.URL)
}

func (k KernelConfig) IsEmpty() bool {
	return k.Ref() == ""
}

type SocketConfig struct {
	Name   string `yaml:"name,omitempty" json:"name,omitempty"`
	Remote string `yaml:"remote" json:"remote"`
	Local  string `yaml:"local,omitempty" json:"local,omitempty"`
}

type DiskConfig struct {
	Name string `yaml:"name,omitempty" json:"name,omitempty"`
	Size string `yaml:"size" json:"size"`
}

type NetworkConfig struct {
	Name string `yaml:"name" json:"name"`
	DHCP *bool  `yaml:"dhcp,omitempty" json:"dhcp,omitempty"`
	IP   string `yaml:"ip,omitempty" json:"ip,omitempty"`
}

type NetFileConfig struct {
	Name      string `yaml:"name" json:"name"`
	Mode      string `yaml:"mode,omitempty" json:"mode,omitempty"`
	Subnet    string `yaml:"subnet,omitempty" json:"subnet,omitempty"`
	Gateway   string `yaml:"gateway,omitempty" json:"gateway,omitempty"`
	Bridge    string `yaml:"bridge,omitempty" json:"bridge,omitempty"`
	RangeFrom string `yaml:"range_from,omitempty" json:"range_from,omitempty"`
	RangeTo   string `yaml:"range_to,omitempty" json:"range_to,omitempty"`
}

func LoadNetFile(path string) ([]NetFileConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	var list []NetFileConfig
	if len(root.Content) > 0 && root.Content[0].Kind == yaml.SequenceNode {
		if err := yaml.Unmarshal(data, &list); err != nil {
			return nil, err
		}
	} else {
		var wrapper struct {
			Networks []NetFileConfig `yaml:"networks"`
		}
		if err := yaml.Unmarshal(data, &wrapper); err == nil && wrapper.Networks != nil {
			list = wrapper.Networks
		} else {
			var single NetFileConfig
			if err := yaml.Unmarshal(data, &single); err != nil {
				return nil, err
			}
			if strings.TrimSpace(single.Name) != "" {
				list = []NetFileConfig{single}
			}
		}
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("no networks defined in %s", path)
	}
	seen := map[string]bool{}
	for i := range list {
		name := strings.TrimSpace(list[i].Name)
		if name == "" {
			return nil, fmt.Errorf("networks[%d]: network name is required", i)
		}
		if seen[name] {
			return nil, fmt.Errorf("networks[%d]: duplicate network name %q", i, name)
		}
		seen[name] = true
		list[i].Name = name
	}
	return list, nil
}

type MountConfig struct {
	Host     string `yaml:"host" json:"host"`
	Guest    string `yaml:"guest" json:"guest"`
	Writable bool   `yaml:"writable" json:"writable"`
}

type SSHConfig struct {
	User           string   `yaml:"user" json:"user"`
	Port           int      `yaml:"port" json:"port"`
	AuthorizedKeys []string `yaml:"authorized_keys" json:"authorized_keys"`
}

type CloudInitConfig struct {
	Hostname string   `yaml:"hostname" json:"hostname"`
	Packages []string `yaml:"packages" json:"packages"`
	Runcmd   []string `yaml:"runcmd" json:"runcmd"`
	UserData string   `yaml:"user_data" json:"user_data"`
}

func Load(path string) (*VMConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg VMConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func NormalizeArch(arch string) string {
	switch strings.ToLower(strings.TrimSpace(arch)) {
	case "", "arm64", "aarch64":
		return "arm64"
	case "amd64", "x86_64", "x64":
		return "amd64"
	default:
		return strings.ToLower(strings.TrimSpace(arch))
	}
}

func (c *VMConfig) applyDefaults() {
	c.Arch = NormalizeArch(c.Arch)
	if c.CPUs == 0 {
		c.CPUs = 2
	}
	if c.Memory == "" {
		c.Memory = "2GiB"
	}
	if c.Disk == "" {
		c.Disk = "20GiB"
	}
	if c.Network.Name == "" {
		c.Network.Name = "default"
	}
	if c.Network.IP == "" {
		c.Network.IP = "dhcp"
	}
	if c.SSH.User == "" {
		c.SSH.User = "voyager"
	}
	if c.SSH.Port == 0 {
		c.SSH.Port = 22
	}
	if c.CloudInit.Hostname == "" {
		c.CloudInit.Hostname = c.Name
	}
	if c.Kernel.Source == "" && c.Kernel.URL != "" {
		c.Kernel.Source = c.Kernel.URL
	}
	if strings.HasPrefix(c.Kernel.Source, "~/") {
		c.Kernel.Source = ExpandPath(c.Kernel.Source)
	}
	if strings.HasPrefix(c.Kernel.Initrd, "~/") {
		c.Kernel.Initrd = ExpandPath(c.Kernel.Initrd)
	}
	for i := range c.Sockets {
		if c.Sockets[i].Local != "" {
			c.Sockets[i].Local = ExpandPath(c.Sockets[i].Local)
		}
	}
	for i := range c.Mounts {
		c.Mounts[i].Host = ExpandPath(c.Mounts[i].Host)
	}
	for i := range c.Disks {
		if c.Disks[i].Name == "" {
			c.Disks[i].Name = fmt.Sprintf("disk%d", i)
		}
	}
}

func (c *VMConfig) Validate() error {
	if strings.TrimSpace(c.Name) == "" {
		return fmt.Errorf("name is required")
	}
	c.Arch = NormalizeArch(c.Arch)
	if c.Arch != "arm64" && c.Arch != "amd64" {
		return fmt.Errorf("unsupported arch %q (supported: arm64, amd64)", c.Arch)
	}
	if strings.TrimSpace(c.Image) == "" {
		return fmt.Errorf("image is required (e.g. debian:bookworm)")
	}
	if _, err := ParseBytes(c.Memory); err != nil {
		return fmt.Errorf("invalid memory %q: %w", c.Memory, err)
	}
	if _, err := ParseBytes(c.Disk); err != nil {
		return fmt.Errorf("invalid disk %q: %w", c.Disk, err)
	}
	if c.Network.DHCP != nil {
		if *c.Network.DHCP && c.Network.IP != "" && !strings.EqualFold(c.Network.IP, "dhcp") {
			return fmt.Errorf("network cannot set both dhcp: true and ip: %q (choose either dhcp or ip)", c.Network.IP)
		}
		if !*c.Network.DHCP && (c.Network.IP == "" || strings.EqualFold(c.Network.IP, "dhcp")) {
			return fmt.Errorf("network has dhcp: false so a static ip is required")
		}
	}
	for _, m := range c.Mounts {
		if m.Host == "" || m.Guest == "" {
			return fmt.Errorf("mount requires both host and guest paths")
		}
	}
	for _, s := range c.Sockets {
		if strings.TrimSpace(s.Remote) == "" {
			return fmt.Errorf("socket requires a remote path (e.g. /var/run/docker.sock)")
		}
	}
	seen := map[string]bool{"root": true}
	for _, d := range c.Disks {
		if strings.TrimSpace(d.Size) == "" {
			return fmt.Errorf("disk %q requires a size (e.g. 10GiB)", d.Name)
		}
		if _, err := ParseBytes(d.Size); err != nil {
			return fmt.Errorf("invalid size for disk %q: %w", d.Name, err)
		}
		if !validDiskName(d.Name) {
			return fmt.Errorf("disk name %q may contain only letters, digits, '-' or '_'", d.Name)
		}
		if seen[d.Name] {
			return fmt.Errorf("duplicate disk name %q", d.Name)
		}
		seen[d.Name] = true
	}
	return nil
}

func validDiskName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

func ParseBytes(s string) (uint64, error) {
	v := strings.TrimSpace(strings.ToUpper(s))
	mult := uint64(1)
	switch {
	case strings.HasSuffix(v, "GIB"):
		mult = 1024 * 1024 * 1024
		v = strings.TrimSuffix(v, "GIB")
	case strings.HasSuffix(v, "G"), strings.HasSuffix(v, "GB"):
		mult = 1024 * 1024 * 1024
		v = strings.TrimRight(v, "GB")
	case strings.HasSuffix(v, "MIB"):
		mult = 1024 * 1024
		v = strings.TrimSuffix(v, "MIB")
	case strings.HasSuffix(v, "M"), strings.HasSuffix(v, "MB"):
		mult = 1024 * 1024
		v = strings.TrimRight(v, "MB")
	}
	n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return 0, err
	}
	return n * mult, nil
}

func ExpandPath(p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func BaseDir() string {
	if env := os.Getenv("VOYAGER_HOME"); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".voyager"
	}
	return filepath.Join(home, ".voyager")
}
