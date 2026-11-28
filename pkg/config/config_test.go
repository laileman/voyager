package config

import (
	"path/filepath"
	"testing"
)

func TestLoadExampleFull(t *testing.T) {
	cfg, err := Load(filepath.Join("..", "..", "examples", "full.yaml"))
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.Name != "full-debian" || cfg.Image != "debian:bookworm" || cfg.CPUs != 2 {
		t.Fatalf("unexpected basic fields: %+v", cfg)
	}
	mem, err := ParseBytes(cfg.Memory)
	if err != nil || mem != 2*1024*1024*1024 {
		t.Fatalf("unexpected memory bytes: %d, err=%v", mem, err)
	}
	disk, err := ParseBytes(cfg.Disk)
	if err != nil || disk != 20*1024*1024*1024 {
		t.Fatalf("unexpected disk bytes: %d, err=%v", disk, err)
	}
	if len(cfg.Mounts) != 1 || cfg.Mounts[0].Guest != "/mnt/voyager" {
		t.Fatalf("unexpected mounts: %+v", cfg.Mounts)
	}
	if len(cfg.Sockets) != 1 || cfg.Sockets[0].Name != "echo" || cfg.Sockets[0].Remote != "/var/run/voyager-test.sock" {
		t.Fatalf("unexpected sockets: %+v", cfg.Sockets)
	}
}

func TestSocketLocalExpansion(t *testing.T) {
	cfg := &VMConfig{
		Name:  "x",
		Image: "debian:bookworm",
		Sockets: []SocketConfig{
			{Remote: "/var/run/docker.sock", Local: "~/socks/x.sock"},
		},
	}
	cfg.applyDefaults()
	if cfg.Sockets[0].Local == "~/socks/x.sock" {
		t.Fatalf("expected socket.local to be expanded, got %q", cfg.Sockets[0].Local)
	}
}

func TestSocketRequiresRemote(t *testing.T) {
	cfg := &VMConfig{Name: "x", Image: "debian:bookworm", Sockets: []SocketConfig{{Name: "docker"}}}
	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected validation error for socket without remote")
	}
}

func TestDisksDefaultsAndValidation(t *testing.T) {
	cfg := &VMConfig{
		Name:  "x",
		Image: "debian:bookworm",
		Disks: []DiskConfig{
			{Size: "10GiB"},
			{Name: "logs", Size: "512MiB"},
		},
	}
	cfg.applyDefaults()
	if cfg.Disks[0].Name != "disk0" {
		t.Fatalf("expected default disk name, got %q", cfg.Disks[0].Name)
	}
	if cfg.Disks[1].Name != "logs" {
		t.Fatalf("expected explicit name to be kept, got %q", cfg.Disks[1].Name)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	}

	bad := &VMConfig{Name: "x", Image: "debian:bookworm",
		Disks: []DiskConfig{{Name: "data", Size: "nope"}}}
	if err := bad.Validate(); err == nil {
		t.Fatalf("expected error for unparseable disk size")
	}

	dup := &VMConfig{Name: "x", Image: "debian:bookworm",
		Disks: []DiskConfig{{Name: "data", Size: "1GiB"}, {Name: "data", Size: "2GiB"}}}
	if err := dup.Validate(); err == nil {
		t.Fatalf("expected error for duplicate disk name")
	}

	reserved := &VMConfig{Name: "x", Image: "debian:bookworm",
		Disks: []DiskConfig{{Name: "root", Size: "1GiB"}}}
	if err := reserved.Validate(); err == nil {
		t.Fatalf("expected error for reserved disk name")
	}
}

func TestArchAndKernelConfig(t *testing.T) {
	c := &VMConfig{Name: "vm", Arch: "x86_64", Image: "debian:bookworm"}
	c.applyDefaults()
	if c.Arch != "amd64" {
		t.Fatalf("expected normalized arch amd64, got %q", c.Arch)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("unexpected error for amd64: %v", err)
	}

	bad := &VMConfig{Name: "vm", Arch: "riscv64", Image: "debian:bookworm"}
	if err := bad.Validate(); err == nil {
		t.Fatalf("expected error for unsupported arch riscv64")
	}
}
