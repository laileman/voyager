package vm

import (
	"os"
	"path/filepath"
	"testing"

	"voyager/pkg/config"
	"voyager/pkg/network"
)

func TestNetApplyFileReconcilesListAndVMReferencesNetwork(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("VOYAGER_HOME", tmp)

	// 1. 未通过 net apply 创建的网络，VM 直接引用应当报错
	ref := &config.VMConfig{
		Name:    "ref",
		Network: config.NetworkConfig{Name: "lab", IP: "192.168.65.210"},
	}
	if _, err := ensureNetwork(ref, nil); err == nil {
		t.Fatal("referencing an unknown network must fail when not created via net apply")
	}

	// 2. 两个网络如果配置了相同 bridge 必须报错
	dupYAML := filepath.Join(tmp, "dup.yaml")
	if err := os.WriteFile(dupYAML, []byte(`networks:
  - name: net1
    subnet: 192.168.65.0/24
    bridge: bridge101
  - name: net2
    subnet: 192.168.66.0/24
    bridge: bridge101
`), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := network.ApplyFile(dupYAML, nil); err == nil {
		t.Fatal("expected error when two networks share the same bridge")
	}

	// 3. 通过 net YAML 列表一次创建多个网络（default, lab, dev），每个 bridge 和 subnet 均不同
	netYAML := filepath.Join(tmp, "nets.yaml")
	if err := os.WriteFile(netYAML, []byte(`networks:
  - name: default
    subnet: 192.168.64.0/24
    bridge: bridge100
    range_from: 192.168.64.100
    range_to: 192.168.64.199
  - name: lab
    subnet: 192.168.65.0/24
    bridge: bridge101
    range_from: 192.168.65.200
    range_to: 192.168.65.220
  - name: dev
    subnet: 192.168.66.0/24
    bridge: bridge102
    range_from: 192.168.66.100
    range_to: 192.168.66.199
`), 0644); err != nil {
		t.Fatal(err)
	}
	actions, err := network.ApplyFile(netYAML, nil)
	if err != nil || len(actions) != 3 {
		t.Fatalf("unexpected ApplyFile result: actions=%+v err=%v", actions, err)
	}

	// 4. VM YAML 仅引用已创建的 lab 网络并使用区间内静态 IP
	got, err := ensureNetwork(ref, nil)
	if err != nil {
		t.Fatalf("ensureNetwork failed after net apply: %v", err)
	}
	if got.Name != "lab" || got.Bridge != "bridge101" || got.RangeTo != "192.168.65.220" {
		t.Fatalf("unexpected network: %+v", got)
	}

	// 5. 修改 net YAML：更新 lab、删除 dev、新增 staging（bridge103），再次 apply 应同步增删改
	if err := os.WriteFile(netYAML, []byte(`networks:
  - name: default
    subnet: 192.168.64.0/24
    bridge: bridge100
    range_from: 192.168.64.100
    range_to: 192.168.64.199
  - name: lab
    subnet: 192.168.65.0/24
    bridge: bridge101
    range_from: 192.168.65.200
    range_to: 192.168.65.230
  - name: staging
    subnet: 192.168.67.0/24
    bridge: bridge103
    range_from: 192.168.67.100
    range_to: 192.168.67.199
`), 0644); err != nil {
		t.Fatal(err)
	}
	actions2, err := network.ApplyFile(netYAML, nil)
	if err != nil {
		t.Fatalf("reconcile ApplyFile failed: %v", err)
	}
	byName := map[string]string{}
	for _, a := range actions2 {
		byName[a.Name] = a.Action
	}
	if byName["default"] != "unchanged" || byName["lab"] != "updated" || byName["staging"] != "created" || byName["dev"] != "deleted" {
		t.Fatalf("unexpected reconciliation actions: %+v", actions2)
	}
	if _, err := network.Get("dev"); err == nil {
		t.Fatal("removed network 'dev' should have been deleted from store")
	}
	if stg, err := network.Get("staging"); err != nil || stg.Bridge != "bridge103" {
		t.Fatalf("added network 'staging' not found: %+v err=%v", stg, err)
	}

	// 6. 静态 IP 超出该网络定义的静态区间时必须被拒绝
	badIP := &config.VMConfig{
		Name:    "bad",
		Network: config.NetworkConfig{Name: "lab", IP: "192.168.65.50"},
	}
	if _, err := ensureNetwork(badIP, nil); err == nil {
		t.Fatal("static IP outside network range must be rejected")
	}
}

func TestEnsureNetworkUsesExistingDefault(t *testing.T) {
	t.Setenv("VOYAGER_HOME", t.TempDir())

	got, err := ensureNetwork(&config.VMConfig{
		Network: config.NetworkConfig{Name: "default", IP: "192.168.64.150"},
	}, nil)
	if err != nil {
		t.Fatalf("ensureNetwork failed: %v", err)
	}
	if got.Name != "default" || got.Bridge != "bridge100" {
		t.Fatalf("unexpected default network: %+v", got)
	}
	if _, err := ensureNetwork(&config.VMConfig{
		Network: config.NetworkConfig{Name: "default", IP: "192.168.64.5"},
	}, nil); err == nil {
		t.Fatal("static IP outside the default range must be rejected")
	}
}
