package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"voyager/pkg/cloudinit"
	"voyager/pkg/config"
)

func TestBuildVZConfigValidation(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("VOYAGER_HOME", tmpHome)

	cfg, err := config.Load(filepath.Join("..", "..", "examples", "full.yaml"))
	if err != nil {
		t.Fatalf("Load config failed: %v", err)
	}
	// Replace mount host with temp dir for isolated test
	cfg.Mounts[0].Host = filepath.Join(tmpHome, "shared")
	cfg.Disks = nil

	vmDir := Dir(cfg.Name)
	if err := os.MkdirAll(vmDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Create 64MB sparse raw disk for VZ configuration validation test
	diskPath := filepath.Join(vmDir, "root.raw")
	f, err := os.Create(diskPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Truncate(64 * 1024 * 1024)
	_ = f.Close()

	if _, err := cloudinit.BuildSeedISO(cfg, "192.168.64.1", vmDir); err != nil {
		t.Fatalf("BuildSeedISO failed: %v", err)
	}

	st := &State{
		Name:     cfg.Name,
		Config:   *cfg,
		Status:   "Stopped",
		MAC:      GenerateMAC(),
		DiskPath: diskPath,
	}

	vzCfg, rt, err := BuildVZConfig(st)
	if err != nil {
		if strings.Contains(err.Error(), "com.apple.security.virtualization") {
			t.Skipf("test binary skipped: %v", err)
		}
		t.Fatalf("BuildVZConfig failed: %v", err)
	}
	defer rt.Close()
	if vzCfg == nil {
		t.Fatal("expected non-nil VirtualMachineConfiguration")
	}
}
