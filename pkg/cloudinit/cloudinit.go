package cloudinit

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"voyager/pkg/config"
)

func EnsureSSHKeyPair() (privKeyPath string, pubKey string, err error) {
	sshDir := filepath.Join(config.BaseDir(), "ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		return "", "", err
	}
	privKeyPath = filepath.Join(sshDir, "id_ed25519")
	pubKeyPath := privKeyPath + ".pub"

	if _, err := os.Stat(privKeyPath); os.IsNotExist(err) {
		cmd := exec.Command("ssh-keygen", "-t", "ed25519", "-N", "", "-f", privKeyPath, "-C", "voyager@macos")
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", "", fmt.Errorf("ssh-keygen failed: %v (%s)", err, string(out))
		}
	}
	pubBytes, err := os.ReadFile(pubKeyPath)
	if err != nil {
		return "", "", err
	}
	return privKeyPath, strings.TrimSpace(string(pubBytes)), nil
}

func BuildSeedISO(cfg *config.VMConfig, gateway, vmDir string) (string, error) {
	ciDir := filepath.Join(vmDir, "cidata")
	if err := os.MkdirAll(ciDir, 0755); err != nil {
		return "", err
	}

	_, defaultPubKey, err := EnsureSSHKeyPair()
	if err != nil {
		return "", err
	}
	keys := []string{defaultPubKey}
	for _, k := range cfg.SSH.AuthorizedKeys {
		kPath := config.ExpandPath(k)
		if data, err := os.ReadFile(kPath); err == nil {
			keys = append(keys, strings.TrimSpace(string(data)))
		} else if strings.HasPrefix(k, "ssh-") {
			keys = append(keys, strings.TrimSpace(k))
		}
	}

	metaData := fmt.Sprintf("instance-id: %s\nlocal-hostname: %s\n", cfg.Name, cfg.CloudInit.Hostname)
	if err := os.WriteFile(filepath.Join(ciDir, "meta-data"), []byte(metaData), 0644); err != nil {
		return "", err
	}

	userData := RenderUserData(cfg, keys)
	if err := os.WriteFile(filepath.Join(ciDir, "user-data"), []byte(userData), 0644); err != nil {
		return "", err
	}

	if netCfg := RenderNetworkConfig(cfg, gateway); netCfg != "" {
		if err := os.WriteFile(filepath.Join(ciDir, "network-config"), []byte(netCfg), 0644); err != nil {
			return "", err
		}
	}

	isoPath := filepath.Join(vmDir, "seed.iso")
	_ = os.Remove(isoPath)

	cmd := exec.Command("hdiutil", "makehybrid", "-o", isoPath, "-hfs", "-joliet", "-iso", "-default-volume-name", "cidata", ciDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("hdiutil makehybrid failed: %v (%s)", err, string(out))
	}
	return isoPath, nil
}

func RenderUserData(cfg *config.VMConfig, sshKeys []string) string {
	if strings.TrimSpace(cfg.CloudInit.UserData) != "" {
		return cfg.CloudInit.UserData
	}

	var b strings.Builder
	b.WriteString("#cloud-config\n")
	b.WriteString(fmt.Sprintf("hostname: %s\n", cfg.CloudInit.Hostname))
	b.WriteString("manage_etc_hosts: true\n")
	b.WriteString("users:\n")
	b.WriteString(fmt.Sprintf("  - name: %s\n", cfg.SSH.User))
	b.WriteString("    sudo: ALL=(ALL) NOPASSWD:ALL\n")
	b.WriteString("    groups: users, admin, sudo\n")
	b.WriteString("    shell: /bin/bash\n")
	b.WriteString("    lock_passwd: false\n")
	b.WriteString("    plain_text_passwd: voyager\n")
	b.WriteString("    ssh_authorized_keys:\n")
	for _, k := range sshKeys {
		b.WriteString(fmt.Sprintf("      - %s\n", k))
	}
	b.WriteString("ssh_pwauth: true\n")

	if len(cfg.CloudInit.Packages) > 0 {
		b.WriteString("package_update: true\n")
		b.WriteString("packages:\n")
		for _, p := range cfg.CloudInit.Packages {
			b.WriteString(fmt.Sprintf("  - %s\n", p))
		}
	}

	var cmds []string
	for i, m := range cfg.Mounts {
		tag := fmt.Sprintf("mount%d", i)
		opts := "rw,nofail"
		if !m.Writable {
			opts = "ro,nofail"
		}
		cmds = append(cmds,
			fmt.Sprintf("mkdir -p %s", m.Guest),
			fmt.Sprintf("grep -q '%s' /etc/fstab || echo '%s %s virtiofs %s 0 0' >> /etc/fstab", m.Guest, tag, m.Guest, opts),
			fmt.Sprintf("mount -t virtiofs %s %s || true", tag, m.Guest),
		)
	}
	cmds = append(cmds, cfg.CloudInit.Runcmd...)

	if len(cmds) > 0 {
		b.WriteString("runcmd:\n")
		for _, c := range cmds {
			b.WriteString(fmt.Sprintf("  - [ sh, -c, %q ]\n", c))
		}
	}
	return b.String()
}

func RenderNetworkConfig(cfg *config.VMConfig, gateway string) string {
	var b strings.Builder
	b.WriteString("version: 2\nethernets:\n  id0:\n    match:\n      name: \"en*\"\n")
	if cfg.Network.IP == "" || strings.EqualFold(cfg.Network.IP, "dhcp") {
		b.WriteString("    dhcp4: true\n")
	} else {
		b.WriteString("    dhcp4: false\n")
		b.WriteString(fmt.Sprintf("    addresses: [ %s/24 ]\n", cfg.Network.IP))
		b.WriteString(fmt.Sprintf("    gateway4: %s\n", gateway))
		b.WriteString("    nameservers:\n      addresses: [ 8.8.8.8, 1.1.1.1 ]\n")
	}
	return b.String()
}
