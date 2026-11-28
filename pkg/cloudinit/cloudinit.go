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

	cmd := exec.Command("hdiutil", "makehybrid", "-o", isoPath, "-joliet", "-iso", "-default-volume-name", "cidata", ciDir)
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
	// Ensure Virtio console (hvc0) has a login getty and GRUB outputs serial logs to hvc0
	// so ~/.voyager/vms/<name>/console.log receives output even under EFI boot.
	const consoleSetup = `(systemctl start serial-getty@hvc0.service 2>/dev/null || true) && ` +
		`if [ -f /etc/default/grub ] && ! grep -q 'console=hvc0' /etc/default/grub; then ` +
		`  sed -i 's/GRUB_CMDLINE_LINUX_DEFAULT="\(.*\)"/GRUB_CMDLINE_LINUX_DEFAULT="\1 console=hvc0"/' /etc/default/grub && ` +
		`  (update-grub 2>/dev/null || true); ` +
		`fi`
	cmds = append(cmds, consoleSetup)
	if config.NormalizeArch(cfg.Arch) == "amd64" {
		const rosettaSetup = `mkdir -p /mnt/rosetta && ` +
			`(grep -q '/mnt/rosetta' /etc/fstab || echo 'rosetta /mnt/rosetta virtiofs ro,nofail 0 0' >> /etc/fstab) && ` +
			`(mount -t virtiofs rosetta /mnt/rosetta || true) && ` +
			`(modprobe binfmt_misc || true) && ` +
			`(mountpoint -q /proc/sys/fs/binfmt_misc || mount -t binfmt_misc binfmt_misc /proc/sys/fs/binfmt_misc || true) && ` +
			`if [ -x /mnt/rosetta/rosetta ] && [ -e /proc/sys/fs/binfmt_misc/register ]; then ` +
			`  [ -e /proc/sys/fs/binfmt_misc/rosetta ] || echo ':rosetta:M::\x7fELF\x02\x01\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x02\x00\x3e\x00:\xff\xff\xff\xff\xff\xfe\xfe\x00\xff\xff\xff\xff\xff\xff\xff\xff\xfe\xff\xff\xff:/mnt/rosetta/rosetta:OCF' > /proc/sys/fs/binfmt_misc/register || true; ` +
			`  mkdir -p /etc/binfmt.d && echo ':rosetta:M::\x7fELF\x02\x01\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x02\x00\x3e\x00:\xff\xff\xff\xff\xff\xfe\xfe\x00\xff\xff\xff\xff\xff\xff\xff\xff\xfe\xff\xff\xff:/mnt/rosetta/rosetta:OCF' > /etc/binfmt.d/rosetta.conf; ` +
			`fi && ` +
			`if command -v dpkg >/dev/null 2>&1; then dpkg --add-architecture amd64 || true; fi && ` +
			`if [ ! -x /usr/bin/uname.orig ]; then ` +
			`  REAL_UNAME=$(command -v uname || echo /usr/bin/uname); ` +
			`  cp -a "$REAL_UNAME" "${REAL_UNAME}.orig" && ` +
			`  printf '#!/bin/sh\n"%s.orig" "$@" | sed "s/aarch64/x86_64/g; s/arm64/x86_64/g"\n' "$REAL_UNAME" > "$REAL_UNAME" && ` +
			`  chmod 0755 "$REAL_UNAME"; ` +
			`fi && ` +
			`if [ -x /usr/bin/arch ] && [ ! -x /usr/bin/arch.orig ]; then ` +
			`  cp -a /usr/bin/arch /usr/bin/arch.orig && ` +
			`  printf '#!/bin/sh\necho x86_64\n' > /usr/bin/arch && ` +
			`  chmod 0755 /usr/bin/arch; ` +
			`fi`
		cmds = append(cmds, rosettaSetup)
	}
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
