package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestProbeRejectsBeforeStoppingCore(t *testing.T) {
	p := demoPanel(t)
	pair := corePair{"xray", "mihomo"}
	p.newSwitch(pair)
	d := coreDriver{
		active: func() string { return "xray" }, selected: func() (string, error) { return "xray", nil },
		validate: func(string, bool) error { return nil },
		probe:    func(string) error { return errors.New("HTTPS недоступен") },
		command:  func(string) error { t.Fatal("служба не должна измениться"); return nil },
	}
	p.executeSwitch(d, pair, time.Second)
	if p.switchStatus().Phase != "error" {
		t.Fatal(p.switchStatus())
	}
	if _, err := os.Stat(p.marker()); !os.IsNotExist(err) {
		t.Fatal("unexpected recovery marker", err)
	}
}

func TestRestoreRebuildsMissingFirewall(t *testing.T) {
	active, selected, healthy := "xray", "xray", false
	var calls []string
	d := coreDriver{
		active: func() string { return active }, selected: func() (string, error) { return selected, nil },
		ready: func(string) error {
			if !healthy {
				return errors.New("missing firewall")
			}
			return nil
		},
		command: func(action string) error {
			calls = append(calls, action)
			if action == "stop" {
				active = ""
			}
			if action == "start" {
				active, healthy = selected, true
			}
			return nil
		}, interval: time.Millisecond, settle: time.Millisecond, timeLimit: 20 * time.Millisecond,
	}
	if err := d.restore("xray"); err != nil || strings.Join(calls, " ") != "stop start" {
		t.Fatal(err, calls)
	}
	calls = nil
	if err := d.restore("xray"); err != nil || len(calls) != 0 {
		t.Fatal("healthy service was interrupted", err, calls)
	}
}

func TestRestoreDoesNotRestartForUpstreamFailure(t *testing.T) {
	d := coreDriver{
		active: func() string { return "xray" }, selected: func() (string, error) { return "xray", nil },
		ready:   func(string) error { return errCoreTraffic },
		command: func(string) error { t.Fatal("healthy process must not be stopped"); return nil },
	}
	if err := d.restore("xray"); !errors.Is(err, errCoreTraffic) {
		t.Fatal(err)
	}
}

func TestInterruptedRestartRecovery(t *testing.T) {
	p := demoPanel(t)
	if err := p.checkpoint(corePair{"xray", "xray"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.service("restart"); err == nil {
		t.Fatal("pending restart was ignored")
	}
	if _, err := p.service("restart", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.marker()); !os.IsNotExist(err) {
		t.Fatal("checkpoint remains", err)
	}
	if err := p.checkpoint(corePair{"xray", "xray"}); err != nil {
		t.Fatal(err)
	}
	p.demoCore = ""
	p.resumeSwitch()
	awaitPhase(t, p, "returned")
	if p.running() != "xray" {
		t.Fatal("restart not recovered")
	}
}

func TestMihomoProbeProfile(t *testing.T) {
	raw := []byte("redir-port: 7892\ntproxy-port: 7893\ntun: {enable: true}\nexternal-ui: /somewhere\nproxy-providers:\n  main:\n    type: inline\n    override: {udp: true}\n    payload:\n      - {name: main, type: vless, server: example.org, port: 443}\n")
	nodes, err := probeNodes(raw, t.TempDir())
	if err != nil || len(nodes) != 1 || nodes[0]["name"] != "kf-node-1" || nodes[0]["udp"] != true {
		t.Fatal(err, nodes)
	}
	profile, err := probeProfile(nodes, 1234, 1235, "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"redir-port", "tproxy-port", "tun:", "external-ui", "proxy-providers"} {
		if strings.Contains(string(profile), key) {
			t.Fatalf("unsafe field %s in probe", key)
		}
	}
	for _, invalid := range []string{"proxies: []", "proxies: [{type: vless, server: example.org, port: 443, dialer-proxy: other}]", "proxy-providers: {a: {type: http, path: ../outside.yaml}}"} {
		if _, err := probeNodes([]byte(invalid), t.TempDir()); err == nil {
			t.Fatalf("accepted unsupported profile %s", invalid)
		}
	}
}

func TestFirewallRuleMatching(t *testing.T) {
	rules := "-A xkeen -p udp -j TPROXY --on-port 61219 --on-ip 127.0.0.1\n-A xkeen -p tcp -j REDIRECT --to-ports 61219\n"
	if !ruleHas(rules, "TPROXY", "--on-port", 61219, "udp") || !ruleHas(rules, "REDIRECT", "--to-ports", 61219, "tcp") || ruleHas(rules, "TPROXY", "--on-port", 61219, "tcp") || ruleHas(rules, "REDIRECT", "--to-ports", 7892, "tcp") {
		t.Fatal("incorrect firewall match")
	}
}

func TestXKeenLifecycleChildOutput(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("POSIX shell")
	}
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(base, "child-finished")
	script := "#!/bin/sh\n(sleep 2; printf output; printf done > '" + strings.ReplaceAll(marker, "'", "'\\''") + "') &\nexit 0\n"
	if err := os.WriteFile(filepath.Join(base, "bin", "xkeen"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	p := &panel{base: base}
	if _, err := p.run(5, "xkeen", "-start"); err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(4 * time.Second); time.Now().Before(until); {
		if _, err := os.Stat(marker); err == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("background process lost its output descriptor")
}

// Run explicitly on a router. This performs only read-only Xray checks and an
// isolated loopback Mihomo probe, with no XKeen or firewall commands.
func TestRouterCoreSafety(t *testing.T) {
	if os.Getenv("KEENFLOW_ROUTER_PROBE") != "1" {
		t.Skip("router only")
	}
	p := &panel{base: "/opt", data: t.TempDir(), cores: map[string]string{"xray": "installed", "mihomo": "installed"}}
	if err := p.coreReady("xray"); err != nil {
		t.Fatal("Xray readiness:", err)
	}
	err := p.preflight(p.control(false), corePair{"xray", "mihomo"})
	if err != nil {
		if !strings.Contains(err.Error(), "не подтвердил HTTPS") {
			t.Fatal("unexpected preflight failure:", err)
		}
		if _, statErr := os.Stat(p.marker()); !os.IsNotExist(statErr) {
			t.Fatal("unexpected checkpoint", statErr)
		}
		t.Log("Mihomo preflight blocked:", err)
	} else {
		t.Log("Mihomo preflight passed")
	}
	if p.running() != "xray" {
		t.Fatal("working core changed")
	}
	selected, err := p.configuredCore()
	if err != nil || selected != "xray" {
		t.Fatal("selector changed", err)
	}
}
