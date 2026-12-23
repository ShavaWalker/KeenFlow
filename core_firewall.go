package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/jsonc"
	"go.yaml.in/yaml/v3"
)

type corePorts struct{ redirect, tproxy, http, socks int }

func validPort(v any) int {
	n, err := strconv.Atoi(fmt.Sprint(v))
	if err != nil || n < 1 || n > 65535 {
		return 0
	}
	return n
}

func (p *panel) configuredPorts(core string) (corePorts, error) {
	var ports corePorts
	if core == "mihomo" {
		path, err := p.filePath(core, "config.yaml")
		if err != nil {
			return ports, err
		}
		b, err := readFile(path)
		var c map[string]any
		if err != nil || yaml.Unmarshal(b, &c) != nil {
			return ports, errors.New("Не удалось прочитать порты Mihomo")
		}
		ports = corePorts{validPort(c["redir-port"]), validPort(c["tproxy-port"]), validPort(c["port"]), validPort(c["socks-port"])}
		if n := validPort(c["mixed-port"]); n != 0 {
			ports.http, ports.socks = n, n
		}
		listeners, _ := c["listeners"].([]any)
		for _, v := range listeners {
			l, _ := v.(map[string]any)
			n := validPort(l["port"])
			switch l["type"] {
			case "redir":
				ports.redirect = n
			case "tproxy":
				ports.tproxy = n
			case "http":
				ports.http = n
			case "socks":
				ports.socks = n
			case "mixed":
				ports.http, ports.socks = n, n
			}
		}
		return ports, nil
	}
	for _, name := range p.files()["xray"] {
		path, err := p.filePath("xray", name)
		if err != nil {
			return ports, err
		}
		b, err := readFile(path)
		var c struct {
			Inbounds []map[string]any `json:"inbounds"`
		}
		if err != nil || json.Unmarshal(jsonc.ToJSON(b), &c) != nil {
			return ports, errors.New("Не удалось прочитать порты Xray")
		}
		for _, in := range c.Inbounds {
			n := validPort(in["port"])
			switch in["protocol"] {
			case "dokodemo-door", "tunnel":
				stream, _ := in["streamSettings"].(map[string]any)
				sock, _ := stream["sockopt"].(map[string]any)
				if in["tag"] == "redirect" && sock["tproxy"] != "tproxy" {
					ports.redirect = n
				}
				if in["tag"] == "tproxy" && sock["tproxy"] == "tproxy" {
					ports.tproxy = n
				}
			case "socks", "mixed", "http":
				listen, _ := in["listen"].(string)
				settings, _ := in["settings"].(map[string]any)
				if (listen == "" || listen == "127.0.0.1" || listen == "0.0.0.0") && (settings["auth"] == nil || settings["auth"] == "noauth") {
					if in["protocol"] == "http" {
						ports.http = n
					} else {
						ports.socks = n
					}
				}
			}
		}
	}
	return ports, nil
}

func hookValues(b []byte) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok && (k == "name_client" || k == "mode_proxy" || k == "port_redirect" || k == "port_tproxy") {
			m[k] = strings.Trim(strings.TrimSpace(v), "\"'")
		}
	}
	return m
}

func ruleHas(lines, jump, portFlag string, port int, protocol string) bool {
	for _, line := range strings.Split(lines, "\n") {
		fields := strings.Fields(line)
		pairs := map[string]string{}
		for i := 0; i+1 < len(fields); i++ {
			if strings.HasPrefix(fields[i], "-") {
				pairs[fields[i]] = fields[i+1]
			}
		}
		if pairs["-j"] == jump && (portFlag == "" || pairs[portFlag] == strconv.Itoa(port)) && (protocol == "" || pairs["-p"] == protocol) {
			return true
		}
	}
	return false
}

func (p *panel) firewallReady(core string, ports corePorts) error {
	b, err := os.ReadFile(filepath.Join(p.base, "etc/ndm/netfilter.d/proxy.sh"))
	if err != nil {
		return errors.New("XKeen не восстановил файл правил прозрачного прокси")
	}
	h := hookValues(b)
	if h["name_client"] != core {
		return errors.New("Правила XKeen относятся к другому ядру")
	}
	type check struct {
		table, jump, flag, proto string
		port                     int
	}
	var checks []check
	redirect, tproxy := validPort(h["port_redirect"]), validPort(h["port_tproxy"])
	switch h["mode_proxy"] {
	case "Mixed":
		checks = []check{{"nat", "REDIRECT", "--to-ports", "tcp", redirect}, {"mangle", "TPROXY", "--on-port", "udp", tproxy}}
	case "Redirect":
		checks = []check{{"nat", "REDIRECT", "--to-ports", "tcp", redirect}}
	case "TProxy":
		checks = []check{{"mangle", "TPROXY", "--on-port", "tcp", tproxy}, {"mangle", "TPROXY", "--on-port", "udp", tproxy}}
	default:
		return errors.New("Не удалось определить режим перехвата XKeen")
	}
	iptables := p.program("iptables")
	if iptables == "" {
		iptables, _ = exec.LookPath("iptables")
	}
	if iptables == "" {
		return errors.New("Не найден iptables для проверки правил XKeen")
	}
	rules := func(table, chain string) string {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, iptables, "-t", table, "-S", chain).Output()
		if err != nil {
			return ""
		}
		return string(out)
	}
	for _, c := range checks {
		expected := ports.redirect
		if c.table == "mangle" {
			expected = ports.tproxy
		}
		if c.port == 0 || c.port != expected || !ruleHas(rules(c.table, "PREROUTING"), "xkeen", "", 0, "") || !ruleHas(rules(c.table, "xkeen"), c.jump, c.flag, c.port, c.proto) {
			return errors.New("Правила iptables или порты перехвата XKeen не соответствуют конфигурации " + coreName(core))
		}
	}
	return nil
}
