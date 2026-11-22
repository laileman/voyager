package network

import (
	"fmt"
	"net"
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
	if ip, ok := lookupARP(target); ok {
		return ip, nil
	}

	_ = exec.Command("ping", "-c", "1", "-W", "600", broadcastAddr(ipnet)).Run()
	if ip, ok := lookupARP(target); ok {
		return ip, nil
	}

	sweep(ipnet, 64)
	if ip, ok := lookupARP(target); ok {
		return ip, nil
	}
	return "", fmt.Errorf("could not discover IP for MAC %s on %s", mac, subnet)
}

func lookupARP(mac string) (string, bool) {
	for ip, hw := range arpTable() {
		if hw == mac {
			return ip, true
		}
	}
	return "", false
}

func arpTable() map[string]string {
	rib, err := route.FetchRIB(syscall.AF_INET, route.RIBType(syscall.NET_RT_FLAGS), syscall.RTF_LLINFO)
	if err != nil {
		return nil
	}
	msgs, err := route.ParseRIB(route.RIBType(syscall.NET_RT_FLAGS), rib)
	if err != nil {
		return nil
	}
	table := make(map[string]string, len(msgs))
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
