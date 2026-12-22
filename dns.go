package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"time"
)

func dnsServers(path string) []string {
	lines := strings.Split(read(path), "\n")
	seen := map[string]bool{}
	servers := []string{}
	for _, line := range lines {
		f := strings.Fields(strings.SplitN(line, "#", 2)[0])
		if len(f) < 2 || f[0] != "nameserver" || net.ParseIP(f[1]) == nil || seen[f[1]] {
			continue
		}
		seen[f[1]] = true
		servers = append(servers, f[1])
	}
	return servers
}

func dnsLookup(server, network string) (time.Duration, error) {
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	r := &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, _ string, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, network, net.JoinHostPort(server, "53"))
		},
	}
	_, err := r.LookupHost(ctx, "example.com")
	return time.Since(started), err
}

func port53(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n")[1:] {
		f := strings.Fields(line)
		if len(f) > 1 {
			parts := strings.Split(f[1], ":")
			if len(parts) == 2 && strings.EqualFold(parts[1], "0035") {
				return true
			}
		}
	}
	return false
}

func (p *panel) dnsDiagnostics() (obj, error) {
	if p.demo {
		return obj{
			"status":    "ok",
			"config":    []string{"192.168.1.1"},
			"udp53":     true,
			"tcp53":     true,
			"listeners": []string{"AdGuard Home · 192.168.1.91:53"},
			"checks":    []obj{{"server": "1.1.1.1", "udp": true, "tcp": true, "udpMs": 34, "tcpMs": 71}, {"server": "9.9.9.9", "udp": true, "tcp": true, "udpMs": 58, "tcpMs": 96}},
		}, nil
	}
	servers := dnsServers("/opt/etc/resolv.conf")
	if len(servers) == 0 {
		servers = dnsServers("/etc/resolv.conf")
	}
	checks := []obj{}
	udpOK, tcpOK := false, false
	for _, server := range servers {
		udpTime, udpErr := dnsLookup(server, "udp")
		tcpTime, tcpErr := dnsLookup(server, "tcp")
		udp := udpErr == nil
		tcp := tcpErr == nil
		udpOK = udpOK || udp
		tcpOK = tcpOK || tcp
		row := obj{"server": server, "udp": udp, "tcp": tcp, "udpMs": udpTime.Milliseconds(), "tcpMs": tcpTime.Milliseconds()}
		if udpErr != nil && tcpErr != nil {
			row["error"] = "Нет ответа по UDP и TCP"
		} else if udpErr != nil {
			row["error"] = "UDP не отвечает, TCP работает"
		}
		checks = append(checks, row)
	}
	udpListener := port53("/proc/net/udp") || port53("/proc/net/udp6")
	tcpListener := port53("/proc/net/tcp") || port53("/proc/net/tcp6")
	status := "ok"
	if len(servers) == 0 || !udpOK {
		status = "warning"
	}
	result := obj{
		"status":    status,
		"config":    servers,
		"udp53":     udpListener,
		"tcp53":     tcpListener,
		"listeners": []string{},
		"checks":    checks,
	}
	if !udpListener && !tcpListener {
		result["listeners"] = []string{"Порт 53 не найден среди локальных слушателей"}
	}
	if !udpOK {
		result["hint"] = "UDP DNS не отвечает. Проверьте AdGuard Home, firewall и резервные DNS через tcp:// или DoH."
	} else if !tcpOK {
		result["hint"] = "TCP DNS не отвечает. Резервные DNS лучше оставить в основном UDP-режиме."
	}
	return result, nil
}

func dnsDiagnosticText(v obj) string {
	if v["status"] == "ok" {
		return "DNS отвечает по настроенным каналам"
	}
	return fmt.Sprint(v["hint"])
}
