package network

import (
	"net"
	"testing"

	"voyager/pkg/config"
)

func TestNormalizeMAC(t *testing.T) {
	cases := map[string]string{
		"52:54:00:12:e3:4d": "52:54:00:12:e3:4d",
		"52:54:0:12:e3:4d":  "52:54:00:12:e3:4d",
		"52:54:0:1:2:3":     "52:54:00:01:02:03",
		"bogus":             "",
	}
	for in, want := range cases {
		if got := normalizeMAC(in); got != want {
			t.Errorf("normalizeMAC(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBroadcastAddr(t *testing.T) {
	_, ipnet, err := net.ParseCIDR("192.168.64.0/24")
	if err != nil {
		t.Fatal(err)
	}
	if got := broadcastAddr(ipnet); got != "192.168.64.255" {
		t.Fatalf("unexpected broadcast: %s", got)
	}
}

func TestNetworkCRUD(t *testing.T) {
	t.Setenv("VOYAGER_HOME", t.TempDir())

	def, err := EnsureDefault()
	if err != nil {
		t.Fatalf("EnsureDefault failed: %v", err)
	}
	if def.Subnet != sharedSubnet || def.Gateway != sharedGateway || def.Bridge != sharedBridge {
		t.Fatalf("unexpected default network: %+v", def)
	}
	if _, err := EnsureDefault(); err != nil {
		t.Fatalf("EnsureDefault must be idempotent: %v", err)
	}

	lab := Network{
		Name:      "lab",
		Subnet:    "192.168.65.0/24",
		Bridge:    "bridge101",
		RangeFrom: "192.168.65.200",
		RangeTo:   "192.168.65.220",
	}
	if err := Create(lab); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if err := Create(lab); err == nil {
		t.Fatal("creating a duplicate network must fail")
	}

	got, err := Get("lab")
	if err != nil || got.Name != "lab" || got.Bridge != "bridge101" || got.RangeSize() != 21 {
		t.Fatalf("unexpected get result: %+v, err=%v", got, err)
	}
	if !got.ContainsIP("192.168.65.210") || got.ContainsIP("192.168.65.150") {
		t.Fatalf("ContainsIP misbehaved for %+v", got)
	}

	updated, err := Update("lab", func(n *Network) error {
		n.RangeTo = "192.168.65.230"
		return nil
	})
	if err != nil || updated.RangeTo != "192.168.65.230" {
		t.Fatalf("Update failed: %+v, err=%v", updated, err)
	}

	nets, err := List()
	if err != nil || len(nets) != 2 {
		t.Fatalf("expected 2 networks, got %d, err=%v", len(nets), err)
	}

	if err := Delete("lab"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if _, err := Get("lab"); err == nil {
		t.Fatal("network should be gone after delete")
	}
}

func TestNetworkValidationAndStaticIP(t *testing.T) {
	t.Setenv("VOYAGER_HOME", t.TempDir())

	bad := Default()
	bad.Name = "bad"
	bad.RangeFrom, bad.RangeTo = "192.168.64.50", "192.168.64.40"
	if err := Create(bad); err == nil {
		t.Fatal("reversed range must be rejected")
	}

	badSubnet := Default()
	badSubnet.Name = "badsubnet"
	badSubnet.Subnet = "10.0.0.0/16"
	badSubnet.Bridge = "bridge101"
	if err := Create(badSubnet); err == nil {
		t.Fatalf("expected error for non-/24 subnet")
	}

	// Duplicate bridge must be rejected
	if _, err := EnsureDefault(); err != nil {
		t.Fatal(err)
	}
	dupBridge := Network{Name: "dupbridge", Subnet: "192.168.65.0/24", Bridge: "bridge100"}
	if err := Create(dupBridge); err == nil {
		t.Fatal("expected error when two networks share the same bridge")
	}

	outside := Default()
	outside.Name = "outside"
	outside.Subnet = "192.168.65.0/24"
	outside.Bridge = "bridge102"
	outside.RangeFrom, outside.RangeTo = "10.0.0.10", "10.0.0.20"
	if err := Create(outside); err == nil {
		t.Fatal("range outside the shared segment must be rejected")
	}

	if _, err := FromConfig(config.NetworkConfig{IP: "192.168.64.50"}); err == nil {
		t.Fatal("static IP outside the default range must be rejected")
	}
	n, err := FromConfig(config.NetworkConfig{IP: "192.168.64.120"})
	if err != nil || n.Name != "default" {
		t.Fatalf("unexpected FromConfig result: %+v, err=%v", n, err)
	}
	if _, err := FromConfig(config.NetworkConfig{Name: "missing"}); err == nil {
		t.Fatal("unknown network must be rejected")
	}
}
