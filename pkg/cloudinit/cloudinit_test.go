package cloudinit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"voyager/pkg/config"
	"voyager/pkg/image"
)

func TestResolveTemplatesAndBuildSeedISO(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("VOYAGER_HOME", tmpHome)

	tpl, err := image.Resolve("debian")
	if err != nil || tpl.Alias != "debian:bookworm" {
		t.Fatalf("expected debian:bookworm, got %+v, err=%v", tpl, err)
	}

	cfg, err := config.Load(filepath.Join("..", "..", "examples", "full.yaml"))
	if err != nil {
		t.Fatalf("Load example failed: %v", err)
	}

	vmDir := filepath.Join(tmpHome, "vms", cfg.Name)
	isoPath, err := BuildSeedISO(cfg, "192.168.64.1", vmDir)
	if err != nil {
		t.Fatalf("BuildSeedISO failed: %v", err)
	}

	info, err := os.Stat(isoPath)
	if err != nil || info.Size() == 0 {
		t.Fatalf("expected non-empty seed.iso, err=%v", err)
	}

	ud, err := os.ReadFile(filepath.Join(vmDir, "cidata", "user-data"))
	if err != nil {
		t.Fatalf("read user-data failed: %v", err)
	}
	if !strings.Contains(string(ud), "mount0 /mnt/voyager virtiofs") || !strings.Contains(string(ud), "ssh-ed25519") {
		t.Fatalf("unexpected user-data content:\n%s", string(ud))
	}
}
