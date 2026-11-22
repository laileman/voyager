package network

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"voyager/pkg/config"
)

// sharedSegment describes the single real layer-2 segment provided by macOS
// vmnet in shared mode: bridge100 with NAT to the public internet.
const (
	sharedSubnet  = "192.168.64.0/24"
	sharedGateway = "192.168.64.1"
	sharedBridge  = "bridge100"
)

// DefaultRange is the address window handed out to statically addressed VMs.
// macOS vmnet DHCP allocates from the low end of the segment, so reserving the
// upper half keeps static assignments from colliding with DHCP leases.
const (
	defaultRangeFrom = "192.168.64.100"
	defaultRangeTo   = "192.168.64.199"
)

// Network is a named, persisted layer-2 network definition. Every definition
// lives on the vmnet shared segment; the definition pins the IP window used for
// static addressing and the gateway guests are configured with.
type Network struct {
	Name      string    `json:"name"`
	Mode      string    `json:"mode"`
	Subnet    string    `json:"subnet"`
	Gateway   string    `json:"gateway"`
	Bridge    string    `json:"bridge"`
	RangeFrom string    `json:"range_from"`
	RangeTo   string    `json:"range_to"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func Default() Network {
	return Network{
		Name:      "default",
		Mode:      "shared-l2",
		Subnet:    sharedSubnet,
		Gateway:   sharedGateway,
		Bridge:    sharedBridge,
		RangeFrom: defaultRangeFrom,
		RangeTo:   defaultRangeTo,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
}

func StoreDir() string {
	return filepath.Join(config.BaseDir(), "networks")
}

func path(name string) string {
	return filepath.Join(StoreDir(), name+".json")
}

// EnsureDefault creates the built-in network on first use.
func EnsureDefault() (Network, error) {
	n, err := Get("default")
	if err == nil {
		return n, nil
	}
	def := Default()
	if err := Create(def); err != nil {
		return Network{}, err
	}
	return def, nil
}

func List() ([]Network, error) {
	entries, err := os.ReadDir(StoreDir())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var nets []Network
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		n, err := Get(strings.TrimSuffix(e.Name(), ".json"))
		if err != nil {
			continue
		}
		nets = append(nets, n)
	}
	sort.Slice(nets, func(i, j int) bool { return nets[i].Name < nets[j].Name })
	return nets, nil
}

func Get(name string) (Network, error) {
	data, err := os.ReadFile(path(name))
	if err != nil {
		return Network{}, fmt.Errorf("network %q not found", name)
	}
	var n Network
	if err := json.Unmarshal(data, &n); err != nil {
		return Network{}, err
	}
	return n, nil
}

func Create(n Network) error {
	if err := n.validate(); err != nil {
		return err
	}
	if _, err := os.Stat(path(n.Name)); err == nil {
		return fmt.Errorf("network %q already exists", n.Name)
	}
	if err := checkUniqueBridgeAndSubnet(n); err != nil {
		return err
	}
	if err := os.MkdirAll(StoreDir(), 0755); err != nil {
		return err
	}
	if n.CreatedAt.IsZero() {
		n.CreatedAt = time.Now()
	}
	n.UpdatedAt = time.Now()
	return write(n)
}

// Update applies mutate to the stored network and persists the result.
func Update(name string, mutate func(*Network) error) (Network, error) {
	n, err := Get(name)
	if err != nil {
		return Network{}, err
	}
	if err := mutate(&n); err != nil {
		return Network{}, err
	}
	if err := n.validate(); err != nil {
		return Network{}, err
	}
	if err := checkUniqueBridgeAndSubnet(n); err != nil {
		return Network{}, err
	}
	n.UpdatedAt = time.Now()
	if err := write(n); err != nil {
		return Network{}, err
	}
	return n, nil
}

// checkUniqueBridgeAndSubnet ensures that every stored network uses a distinct
// bridge name and subnet.
func checkUniqueBridgeAndSubnet(cand Network) error {
	nets, err := List()
	if err != nil {
		return nil
	}
	for _, other := range nets {
		if other.Name == cand.Name {
			continue
		}
		if other.Bridge == cand.Bridge {
			return fmt.Errorf("bridge %q is already used by network %q (each network must use a distinct bridge)", cand.Bridge, other.Name)
		}
		if other.Subnet == cand.Subnet {
			return fmt.Errorf("subnet %q is already used by network %q (each network must use a distinct subnet)", cand.Subnet, other.Name)
		}
	}
	return nil
}

func Delete(name string) error {
	if _, err := Get(name); err != nil {
		return err
	}
	return os.Remove(path(name))
}

func write(n Network) error {
	if err := os.MkdirAll(StoreDir(), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(n, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path(n.Name), data, 0644)
}

func (n *Network) validate() error {
	if strings.TrimSpace(n.Name) == "" {
		return fmt.Errorf("network name is required")
	}
	if n.Mode == "" {
		n.Mode = "shared-l2"
	}
	if n.Mode != "shared-l2" {
		return fmt.Errorf("unsupported mode %q (only \"shared-l2\" is supported on macOS)", n.Mode)
	}
	if n.Subnet == "" {
		if n.Name == "default" {
			n.Subnet = sharedSubnet
		} else if ip := v4(n.RangeFrom); ip != nil {
			n.Subnet = fmt.Sprintf("%d.%d.%d.0/24", ip[0], ip[1], ip[2])
		} else {
			n.Subnet = NextSubnet(n.Name)
		}
	}
	ip, ipnet, err := net.ParseCIDR(n.Subnet)
	if err != nil || ip.To4() == nil {
		return fmt.Errorf("invalid IPv4 subnet %q", n.Subnet)
	}
	ones, bits := ipnet.Mask.Size()
	if ones != 24 || bits != 32 {
		return fmt.Errorf("subnet %s must be a /24 IPv4 network (e.g. 192.168.65.0/24)", n.Subnet)
	}
	n.Subnet = ipnet.String()
	expectedGw := hostInSubnet(n.Subnet, 1)
	if n.Gateway == "" {
		n.Gateway = expectedGw
	}
	if n.Gateway != expectedGw {
		return fmt.Errorf("gateway for %s must be %s (got %s)", n.Subnet, expectedGw, n.Gateway)
	}
	if n.Bridge == "" {
		if n.Name == "default" {
			n.Bridge = sharedBridge
		} else {
			n.Bridge = NextBridge(n.Name)
		}
	}
	if n.Name != "default" && n.Bridge == sharedBridge {
		return fmt.Errorf("bridge %q is reserved for network \"default\" (use e.g. bridge101, bridge102)", sharedBridge)
	}
	if n.RangeFrom == "" {
		n.RangeFrom = hostInSubnet(n.Subnet, 100)
	}
	if n.RangeTo == "" {
		n.RangeTo = hostInSubnet(n.Subnet, 199)
	}
	from, to := v4(n.RangeFrom), v4(n.RangeTo)
	if from == nil || to == nil {
		return fmt.Errorf("invalid range %q-%q", n.RangeFrom, n.RangeTo)
	}
	if bytes.Compare(from, to) > 0 {
		return fmt.Errorf("range_from %s must be <= range_to %s", n.RangeFrom, n.RangeTo)
	}
	if !ipnet.Contains(from) || !ipnet.Contains(to) {
		return fmt.Errorf("range %s-%s must be inside %s", n.RangeFrom, n.RangeTo, n.Subnet)
	}
	if gw := v4(n.Gateway); gw != nil && (from.Equal(gw) || to.Equal(gw)) {
		return fmt.Errorf("range cannot include gateway %s", n.Gateway)
	}
	return nil
}


func hostInSubnet(cidr string, host byte) string {
	_, ipnet, err := net.ParseCIDR(cidr)
	if err != nil {
		return ""
	}
	ip4 := ipnet.IP.To4()
	if ip4 == nil {
		return ""
	}
	return net.IPv4(ip4[0], ip4[1], ip4[2], host).String()
}

// NextSubnet picks the next unused 192.168.<65+k>.0/24 subnet across stored networks.
func NextSubnet(excludeName string) string {
	used := map[string]bool{sharedSubnet: true}
	if nets, err := List(); err == nil {
		for _, n := range nets {
			if n.Name == excludeName {
				continue
			}
			used[n.Subnet] = true
		}
	}
	for third := 65; third < 254; third++ {
		cand := fmt.Sprintf("192.168.%d.0/24", third)
		if !used[cand] {
			return cand
		}
	}
	return "10.10.1.0/24"
}

// NextBridge picks the next unused bridge101, bridge102, ... identifier.
func NextBridge(excludeName string) string {
	used := map[string]bool{sharedBridge: true}
	if nets, err := List(); err == nil {
		for _, n := range nets {
			if n.Name == excludeName {
				continue
			}
			if n.Bridge != "" {
				used[n.Bridge] = true
			}
		}
	}
	for idx := 101; idx < 300; idx++ {
		cand := fmt.Sprintf("bridge%d", idx)
		if !used[cand] {
			return cand
		}
	}
	return "bridge101"
}

func v4(ip string) net.IP { return net.ParseIP(ip).To4() }

// ContainsIP reports whether ip falls inside the network's static range.
func (n Network) ContainsIP(ip string) bool {
	p, from, to := v4(ip), v4(n.RangeFrom), v4(n.RangeTo)
	if p == nil || from == nil || to == nil {
		return false
	}
	return bytes.Compare(p, from) >= 0 && bytes.Compare(p, to) <= 0
}

// RangeSize returns how many addresses the static window holds.
func (n Network) RangeSize() int {
	from, to := v4(n.RangeFrom), v4(n.RangeTo)
	if from == nil || to == nil {
		return 0
	}
	count := 0
	for i := 0; i < 4; i++ {
		count = count<<8 | int(to[i]) - int(from[i])
	}
	return count + 1
}

// FromNetFile builds a validated Network from a standalone network YAML item.
func FromNetFile(cfg *config.NetFileConfig) (Network, error) {
	n := Network{
		Name: "default",
		Mode: "shared-l2",
	}
	if cfg != nil {
		if strings.TrimSpace(cfg.Name) != "" {
			n.Name = strings.TrimSpace(cfg.Name)
		}
		if cfg.Mode != "" {
			n.Mode = cfg.Mode
		}
		if cfg.Subnet != "" {
			n.Subnet = cfg.Subnet
		}
		if cfg.Gateway != "" {
			n.Gateway = cfg.Gateway
		}
		if cfg.Bridge != "" {
			n.Bridge = cfg.Bridge
		}
		if cfg.RangeFrom != "" {
			n.RangeFrom = cfg.RangeFrom
		}
		if cfg.RangeTo != "" {
			n.RangeTo = cfg.RangeTo
		}
	}
	return n, n.validate()
}

// ApplyAction describes the reconciliation outcome for one network.
type ApplyAction struct {
	Name    string
	Action  string // "created", "updated", "unchanged", "deleted"
	Network Network
}

// EqualSpec reports whether two networks have the same specification.
func (n Network) EqualSpec(o Network) bool {
	return n.Name == o.Name &&
		n.Mode == o.Mode &&
		n.Subnet == o.Subnet &&
		n.Gateway == o.Gateway &&
		n.Bridge == o.Bridge &&
		n.RangeFrom == o.RangeFrom &&
		n.RangeTo == o.RangeTo
}

// ApplyFile reconciles stored networks against the list declared in a YAML
// file: networks added in the file are created, changed ones are updated, and
// stored networks absent from the file (except the built-in "default") are
// deleted after running checkCanDelete (if provided).
func ApplyFile(path string, checkCanDelete func(name string) error) ([]ApplyAction, error) {
	items, err := config.LoadNetFile(path)
	if err != nil {
		return nil, err
	}
	desiredList := make([]Network, 0, len(items))
	desiredByName := make(map[string]Network, len(items))
	seenBridges := make(map[string]string, len(items))
	seenSubnets := make(map[string]string, len(items))
	for i := range items {
		// Auto-pick unused bridge/subnet within this batch when omitted in YAML.
		item := items[i]
		if item.Subnet == "" && item.Name != "default" {
			if ip := v4(item.RangeFrom); ip != nil {
				item.Subnet = fmt.Sprintf("%d.%d.%d.0/24", ip[0], ip[1], ip[2])
			} else {
				for third := 65; third < 254; third++ {
					cand := fmt.Sprintf("192.168.%d.0/24", third)
					if _, dup := seenSubnets[cand]; !dup {
						item.Subnet = cand
						break
					}
				}
			}
		}
		if item.Bridge == "" && item.Name != "default" {
			for idx := 101; idx < 300; idx++ {
				cand := fmt.Sprintf("bridge%d", idx)
				if _, dup := seenBridges[cand]; !dup {
					item.Bridge = cand
					break
				}
			}
		}
		d, err := FromNetFile(&item)
		if err != nil {
			return nil, fmt.Errorf("network %q: %w", items[i].Name, err)
		}
		if prev, dup := seenBridges[d.Bridge]; dup {
			return nil, fmt.Errorf("network %q: bridge %q is already used by network %q (each network must use a distinct bridge)", d.Name, d.Bridge, prev)
		}
		if prev, dup := seenSubnets[d.Subnet]; dup {
			return nil, fmt.Errorf("network %q: subnet %q is already used by network %q (each network must use a distinct subnet)", d.Name, d.Subnet, prev)
		}
		seenBridges[d.Bridge] = d.Name
		seenSubnets[d.Subnet] = d.Name
		desiredList = append(desiredList, d)
		desiredByName[d.Name] = d
	}

	existingList, err := List()
	if err != nil {
		return nil, err
	}
	existingByName := make(map[string]Network, len(existingList))
	for _, e := range existingList {
		existingByName[e.Name] = e
	}

	// 先校验所有将被删除的网络是否允许删除（例如是否仍被 VM 引用）
	var toDelete []Network
	for _, e := range existingList {
		if _, keep := desiredByName[e.Name]; keep {
			continue
		}
		if e.Name == "default" {
			// Ensure default's bridge100/192.168.64.0/24 isn't hijacked by another network.
			if prev, dup := seenBridges[e.Bridge]; dup {
				return nil, fmt.Errorf("network %q: bridge %q is already used by network %q", prev, e.Bridge, e.Name)
			}
			if prev, dup := seenSubnets[e.Subnet]; dup {
				return nil, fmt.Errorf("network %q: subnet %q is already used by network %q", prev, e.Subnet, e.Name)
			}
			continue
		}
		if checkCanDelete != nil {
			if err := checkCanDelete(e.Name); err != nil {
				return nil, err
			}
		}
		toDelete = append(toDelete, e)
	}

	var actions []ApplyAction
	// Delete removed networks first so freed bridge/subnet names can be reused by newly added networks.
	for _, del := range toDelete {
		if err := Delete(del.Name); err != nil {
			return nil, err
		}
	}

	for _, d := range desiredList {
		cur, exists := existingByName[d.Name]
		if !exists {
			if err := Create(d); err != nil {
				return nil, err
			}
			saved, _ := Get(d.Name)
			actions = append(actions, ApplyAction{Name: d.Name, Action: "created", Network: saved})
			continue
		}
		if cur.EqualSpec(d) {
			actions = append(actions, ApplyAction{Name: d.Name, Action: "unchanged", Network: cur})
			continue
		}
		updated, err := Update(d.Name, func(n *Network) error {
			n.Mode = d.Mode
			n.Subnet = d.Subnet
			n.Gateway = d.Gateway
			n.Bridge = d.Bridge
			n.RangeFrom = d.RangeFrom
			n.RangeTo = d.RangeTo
			return nil
		})
		if err != nil {
			return nil, err
		}
		actions = append(actions, ApplyAction{Name: d.Name, Action: "updated", Network: updated})
	}

	for _, del := range toDelete {
		actions = append(actions, ApplyAction{Name: del.Name, Action: "deleted", Network: del})
	}
	return actions, nil
}

// Plan resolves the network a VM config refers to without mutating the store.
func Plan(cfg config.NetworkConfig) (Network, error) {
	return FromConfig(cfg)
}

// FromConfig adapts a VM YAML network block to a resolved definition.
func FromConfig(cfg config.NetworkConfig) (Network, error) {
	name := cfg.Name
	if name == "" {
		name = "default"
	}
	n, err := Get(name)
	if err != nil {
		if name != "default" {
			return Network{}, err
		}
		if n, err = EnsureDefault(); err != nil {
			return Network{}, err
		}
	}
	if err := checkStaticIP(cfg, n); err != nil {
		return Network{}, err
	}
	return n, nil
}

func checkStaticIP(cfg config.NetworkConfig, n Network) error {
	ip := strings.TrimSpace(cfg.IP)
	if ip == "" || strings.EqualFold(ip, "dhcp") {
		return nil
	}
	if net.ParseIP(ip) == nil {
		return fmt.Errorf("invalid static IP %q", ip)
	}
	if !n.ContainsIP(ip) {
		return fmt.Errorf("static IP %s is outside network %q range %s-%s", ip, n.Name, n.RangeFrom, n.RangeTo)
	}
	return nil
}

// SameRange reports whether two networks share the same static address window.
func (n Network) SameRange(o Network) bool {
	return n.RangeFrom == o.RangeFrom && n.RangeTo == o.RangeTo
}

// IsIPInUse checks the kernel neighbor table for ip, probing it first so a
// sleeping-but-armed guest is detected as well.
func IsIPInUse(ip string) bool {
	for known := range arpTable() {
		if known == ip {
			return true
		}
	}
	_ = execPing(ip)
	for known := range arpTable() {
		if known == ip {
			return true
		}
	}
	return false
}
