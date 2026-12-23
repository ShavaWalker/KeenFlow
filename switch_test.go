package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func awaitPhase(t *testing.T, p *panel, phase string) switchView {
	t.Helper()
	end := time.Now().Add(4 * time.Second)
	for time.Now().Before(end) {
		v := p.switchStatus()
		if v.Phase == phase {
			return v
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("want %s, have %+v", phase, p.switchStatus())
	return switchView{}
}
func TestCoreSwitchAPI(t *testing.T) {
	for _, choice := range []string{"keep", "back", "simulate", "crash"} {
		t.Run(choice, func(t *testing.T) {
			p := demoPanel(t)
			q := request{Source: "xray", Action: "mihomo", Name: choice}
			if _, e := p.api("service", q); e != nil {
				t.Fatal(e)
			}
			if choice != "simulate" {
				v := awaitPhase(t, p, "trial")
				if _, e := os.Stat(p.marker()); e != nil || v.Remaining < 85 {
					t.Fatalf("missing checkpoint or timer: %+v", v)
				}
				if p.running() != "mihomo" {
					t.Fatal("missing process")
				}
				if _, e := p.api("service", request{Action: "stop"}); e == nil {
					t.Fatal("concurrent stop")
				}
				if _, e := p.api("switchDecision", request{Action: "keep", ID: "stale"}); e == nil {
					t.Fatal("stale confirmation")
				}
				if choice == "crash" {
					p.mu.Lock()
					p.demoCore = ""
					p.mu.Unlock()
				} else {
					req := request{Action: choice, ID: v.ID}
					if _, e := p.api("switchDecision", req); e != nil {
						t.Fatal(e)
					}
					if _, e := p.api("switchDecision", req); e == nil {
						t.Fatal("double confirmation")
					}
				}
			}
			phase, want := "returned", "xray"
			if choice == "keep" {
				phase, want = "done", "mihomo"
			}
			awaitPhase(t, p, phase)
			p.ops.Lock()
			defer p.ops.Unlock()
			if p.running() != want || p.selected != want {
				t.Fatal("wrong process")
			}
			if _, err := os.Stat(p.marker()); !os.IsNotExist(err) {
				t.Fatal("checkpoint still exists")
			}
		})
	}
}
func TestCoreGuardTimeoutAndPartialChange(t *testing.T) {
	pair := corePair{"xray", "mihomo"}
	for _, fault := range []string{"timeout", "bad new config", "bad original", "selector unchanged", "start failed", "wrong process", "rollback failed", "stops before selection"} {
		t.Run(fault, func(t *testing.T) {
			p := demoPanel(t)
			p.newSwitch(pair)
			running, selected, calls := "xray", "xray", []string{}
			d := coreDriver{
				active:   func() string { return running },
				selected: func() (string, error) { return selected, nil },
				validate: func(k string, in bool) error {
					if (in && fault == "bad new config") || (!in && fault == "bad original") {
						return errors.New("validation failed")
					}
					return nil
				},
				command: func(s string) error {
					calls = append(calls, s)
					switch s {
					case "mihomo":
						if fault == "selector unchanged" {
							return nil
						}
						running = ""
						if fault == "stops before selection" {
							return errors.New("selector error")
						}
						selected = s
					case "start":
						if selected == "mihomo" && (fault == "start failed" || fault == "rollback failed") {
							return errors.New("start error")
						}
						if fault == "wrong process" && selected == "mihomo" {
							return nil
						}
						running = selected
					case "stop":
						running = ""
					case "xray":
						if fault == "rollback failed" {
							return errors.New("test error")
						}
						selected = s
						running = ""
					default:
						t.Fatal("unexpected action")
					}
					return nil
				}, interval: time.Millisecond, timeLimit: 10 * time.Millisecond,
			}
			p.executeSwitch(d, pair, 20*time.Millisecond)
			v := p.switchStatus()
			switch fault {
			case "bad new config", "bad original":
				if len(calls) != 0 || v.Phase != "error" {
					t.Fatal(v, calls)
				}
			case "rollback failed":
				if _, err := os.Stat(p.marker()); err != nil || v.Phase != "retry" {
					t.Fatal(v, err)
				}
				if _, e := p.api("switchDecision", request{ID: v.ID, Action: "retry"}); e != nil {
					t.Fatal(e)
				}
				awaitPhase(t, p, "returned")
				return
			case "timeout":
				if strings.Join(calls, " ") != "mihomo start stop xray start" {
					t.Fatal(calls)
				}
				fallthrough
			default:
				if v.Phase != "returned" || running != "xray" || selected != "xray" {
					t.Fatal(v, calls)
				}
			}
		})
	}
}
func TestInterruptedCoreSwitch(t *testing.T) {
	p := demoPanel(t)
	p.selected = "mihomo"
	p.demoCore = "mihomo"
	if e := atomic(p.marker(), []byte("{\"From\":\"xray\",\"To\":\"mihomo\"}"), 0600); e != nil {
		t.Fatal(e)
	}
	p.resumeSwitch()
	awaitPhase(t, p, "returned")
	p.ops.Lock()
	p.ops.Unlock()
	if p.running() != "xray" {
		t.Fatal("no recovery")
	}
}
func TestStartXrayAfterStoppedMihomo(t *testing.T) {
	p := demoPanel(t)
	p.demoCore = ""
	p.selected = "mihomo"
	if e := os.WriteFile(filepath.Join(p.dir("mihomo"), "config.yaml"), []byte("["), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := p.api("service", request{Action: "xray", Source: "mihomo"}); e == nil {
		t.Fatal("wrong starting state accepted")
	}
	if _, e := p.api("service", request{Action: "xray"}); e != nil {
		t.Fatal(e)
	}
	awaitPhase(t, p, "done")
	if p.running() != "xray" {
		t.Fatal("xray missing")
	}
}
func TestCoreSelectorAndListener(t *testing.T) {
	p := demoPanel(t)
	p.demo = false
	dir := filepath.Join(p.base, "etc/init.d")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"xray", "mihomo"} {
		if e := os.WriteFile(filepath.Join(dir, "S05xkeen"), []byte("#!/bin/sh\nname_client=\""+name+"\"\n"), 0700); e != nil {
			t.Fatal(e)
		}
		if got, err := p.configuredCore(); err != nil || got != name {
			t.Fatal(got, err)
		}
	}
	for _, s := range []string{"redir-port: 12345", "tproxy-port: 1234", "listeners:\n  - {type: tproxy, port: 23456}"} {
		if !transparentMihomo([]byte(s)) {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"mixed-port: 7890", "tproxy-port: 0", "listeners:\n  - {type: http, port: 8080}"} {
		if transparentMihomo([]byte(s)) {
			t.Fatal(s)
		}
	}
}
