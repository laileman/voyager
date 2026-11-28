package network

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/route"
)

func execPing(ip string) error {
	return exec.Command("ping", "-c", "1", "-W", "600", ip).Run()
}

func DiscoverIP(mac, subnet string) (string, error) {
	_, ipnet, err := net.ParseCIDR(subnet)
	if err != nil {
		return "", err
	}
	target := normalizeMAC(mac)
	if target == "" {
		return "", fmt.Errorf("invalid MAC %q", mac)
	}
	if ip, ok := lookupARP(target, ipnet); ok {
		return ip, nil
	}

	// Fast-path: ping recent DHCP lease IPs in /var/db/dhcpd_leases on this subnet
	// so ARP resolves the guest MAC immediately without flooding 254 incomplete entries.
	for _, leaseIP := range dhcpLeaseIPs(ipnet, target) {
		_ = exec.Command("ping", "-c", "1", "-W", "300", leaseIP).Run()
		if ip, ok := lookupARP(target, ipnet); ok {
			return ip, nil
		}
	}

	_ = exec.Command("ping", "-c", "1", "-W", "600", broadcastAddr(ipnet)).Run()
	if ip, ok := lookupARP(target, ipnet); ok {
		return ip, nil
	}

	sweep(ipnet, 64)
	if ip, ok := lookupARP(target, ipnet); ok {
		return ip, nil
	}
	return "", fmt.Errorf("could not discover IP for MAC %s on %s", mac, subnet)
}

func lookupARP(mac string, ipnet *net.IPNet) (string, bool) {
	for ipStr, hw := range arpTable() {
		if hw != mac {
			continue
		}
		if ipnet != nil {
			if parsed := net.ParseIP(ipStr); parsed == nil || !ipnet.Contains(parsed) {
				continue
			}
		}
		return ipStr, true
	}
	return "", false
}

// dhcpLeaseIPs returns recent lease IPs in /var/db/dhcpd_leases that belong to ipnet.
// If a lease explicitly records hw_address matching mac, that IP is prioritized first.
func dhcpLeaseIPs(ipnet *net.IPNet, targetMAC string) []string {
	data, err := os.ReadFile("/var/db/dhcpd_leases")
	if err != nil {
		return nil
	}
	var exact []string
	var candidates []string
	seen := make(map[string]bool)

	blocks := strings.Split(string(data), "}")
	for _, blk := range blocks {
		var ipStr, hwStr string
		for _, line := range strings.Split(blk, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "ip_address=") {
				ipStr = strings.TrimSpace(strings.TrimPrefix(line, "ip_address="))
			} else if strings.HasPrefix(line, "hw_address=") {
				hwStr = strings.TrimSpace(strings.TrimPrefix(line, "hw_address="))
			}
		}
		if ipStr == "" || seen[ipStr] {
			continue
		}
		parsed := net.ParseIP(ipStr)
		if parsed == nil || (ipnet != nil && !ipnet.Contains(parsed)) {
			continue
		}
		seen[ipStr] = true
		if comma := strings.IndexByte(hwStr, ','); comma >= 0 {
			if normalizeMAC(hwStr[comma+1:]) == targetMAC {
				exact = append(exact, ipStr)
				continue
			}
		}
		candidates = append(candidates, ipStr)
	}
	if len(candidates) > 8 {
		candidates = candidates[:8]
	}
	return append(exact, candidates...)
}

func arpTable() map[string]string {
	rib, err := route.FetchRIB(syscall.AF_INET, route.RIBType(syscall.NET_RT_FLAGS), syscall.RTF_LLINFO)
	table := make(map[string]string)
	if err == nil {
		if msgs, err := route.ParseRIB(route.RIBType(syscall.NET_RT_FLAGS), rib); err == nil {
			for _, msg := range msgs {
				rm, ok := msg.(*route.RouteMessage)
				if !ok || len(rm.Addrs) <= syscall.RTAX_GATEWAY {
					continue
				}
				dst, ok := rm.Addrs[syscall.RTAX_DST].(*route.Inet4Addr)
				if !ok {
					continue
				}
				gw, ok := rm.Addrs[syscall.RTAX_GATEWAY].(*route.LinkAddr)
				if !ok {
					continue
				}
				hw := formatMAC(gw.Addr)
				if hw == "" {
					continue
				}
				ip := net.IPv4(dst.IP[0], dst.IP[1], dst.IP[2], dst.IP[3]).String()
				table[ip] = hw
			}
		}
	}
	if out, err := exec.Command("/usr/sbin/arp", "-an").Output(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			// Example: ? (192.168.64.15) at 52:54:0:81:f5:9a on bridge100 ifscope [bridge]
			lpar := strings.IndexByte(line, '(')
			rpar := strings.IndexByte(line, ')')
			atIdx := strings.Index(line, ") at ")
			if lpar < 0 || rpar <= lpar || atIdx < 0 {
				continue
			}
			ip := strings.TrimSpace(line[lpar+1 : rpar])
			rest := strings.Fields(line[atIdx+5:])
			if len(rest) == 0 {
				continue
			}
			if hw := normalizeMAC(rest[0]); hw != "" {
				table[ip] = hw
			}
		}
	}
	return table
}

func formatMAC(b []byte) string {
	if len(b) < 6 {
		return ""
	}
	parts := make([]string, 6)
	for i := 0; i < 6; i++ {
		parts[i] = fmt.Sprintf("%02x", b[i])
	}
	return strings.Join(parts, ":")
}

func normalizeMAC(mac string) string {
	groups := strings.Split(strings.TrimSpace(strings.ToLower(mac)), ":")
	if len(groups) != 6 {
		return ""
	}
	for i, g := range groups {
		if len(g) == 1 {
			groups[i] = "0" + g
		} else if len(g) != 2 {
			return ""
		}
	}
	return strings.Join(groups, ":")
}

func broadcastAddr(ipnet *net.IPNet) string {
	ip := ipnet.IP.To4()
	if ip == nil {
		return ipnet.IP.String()
	}
	b := net.IP{ip[0] | ^ipnet.Mask[0], ip[1] | ^ipnet.Mask[1], ip[2] | ^ipnet.Mask[2], ip[3] | ^ipnet.Mask[3]}
	return b.String()
}

func sweep(ipnet *net.IPNet, workers int) {
	ip := ipnet.IP.To4()
	if ip == nil {
		return
	}
	base := fmt.Sprintf("%d.%d.%d.", ip[0], ip[1], ip[2])
	sem := make(chan struct{}, workers)
	done := make(chan struct{})
	for i := 1; i <= 254; i++ {
		sem <- struct{}{}
		go func(host int) {
			defer func() { <-sem; done <- struct{}{} }()
			_ = exec.Command("ping", "-c", "1", "-W", "400", fmt.Sprintf("%s%d", base, host)).Run()
		}(i)
	}
	for i := 1; i <= 254; i++ {
		select {
		case <-done:
		case <-time.After(6 * time.Second):
			return
		}
	}
}

func WaitForIP(mac, subnet string, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ip, err := DiscoverIP(mac, subnet); err == nil {
			return ip, nil
		}
		time.Sleep(2 * time.Second)
	}
	return "", fmt.Errorf("timeout waiting for guest IP (MAC %s)", mac)
}
