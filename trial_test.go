package main

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func trialPanel(t *testing.T, src *panel) *panel {
	t.Helper()
	return &panel{base: src.base, data: t.TempDir(), trial: true, sessions: map[string]time.Time{}, cores: map[string]string{}}
}

func TestTrialIsolated(t *testing.T) {
	live := demoPanel(t)
	p := trialPanel(t, live)
	if n, err := p.copyTrialConfigs(); err != nil || n != 6 {
		t.Fatal(n, err)
	}
	if p.status("")["service"] != false || p.status("")["trial"] != true {
		t.Fatal("trial not visible")
	}
	for _, op := range []string{"service", "switchDecision", "geoUpdate", "switchStatus", "unknown"} {
		for _, action := range []string{"stop", "restart", "start", "xray", "mihomo", "retry"} {
			if _, err := p.api(op, request{Action: action}); !errors.Is(err, errTrial) {
				t.Fatal(op, action, err)
			}
		}
	}
	if _, err := p.run(1, "xkeen", "-start"); !errors.Is(err, errTrial) {
		t.Fatal("trial permits external commands")
	}
	old := map[string]string{}
	for core, files := range live.files() {
		for _, name := range files {
			raw, err := readFile(filepath.Join(live.dir(core), name))
			if err != nil {
				t.Fatal(err)
			}
			b, err := readFile(filepath.Join(p.dir(core), name))
			if err != nil || string(b) != string(raw) {
				t.Fatal(name, err)
			}
			old[name] = sum(raw)
		}
	}
	q := request{Core: "xray", File: "04_outbounds.json", Revision: old["04_outbounds.json"], Text: `{"outbounds":[]}`, Pair: &linkedFile{File: "05_routing.json", Revision: old["05_routing.json"], Text: `{"routing":{"rules":[]}}`}}
	if _, err := p.api("save", q); err != nil {
		t.Fatal(err)
	}
	mih := request{Core: "mihomo", File: "config.yaml", Revision: old["config.yaml"], Text: "proxies: []\n"}
	if _, err := p.api("save", mih); err != nil {
		t.Fatal(err)
	}
	if len(p.backups()) != 3 {
		t.Fatal("expected 3 session backups")
	}
	for _, snap := range p.backups() {
		original, e := readFile(filepath.Join(live.dir(snap.Core), snap.File))
		if e != nil || sum(original) != old[snap.File] {
			t.Fatal("live config changed during trial", snap.File)
		}
		b, err := readFile(filepath.Join(p.dir(snap.Core), snap.File))
		if err != nil || sum(b) == old[snap.File] {
			t.Fatal("copy did not change")
		}
		if _, err := p.api("restore", request{Core: snap.Core, File: snap.File, ID: snap.ID, Revision: sum(b)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.api("feedSave", request{Name: "Example", Text: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(live.data, "subscriptions")); !os.IsNotExist(err) {
		t.Fatal("subscription leaked")
	}
	for core, files := range live.files() {
		for _, name := range files {
			for _, root := range []string{live.dir(core), p.dir(core)} {
				b, err := readFile(filepath.Join(root, name))
				if err != nil || sum(b) != old[name] {
					t.Fatal(name, err)
				}
			}
		}
	}
}

func TestTrialPortAndCleanup(t *testing.T) {
	live := demoPanel(t)
	p := trialPanel(t, live)
	root := t.TempDir()
	keep := filepath.Join(root, "unrelated")
	if err := os.WriteFile(keep, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	check := func() {
		items, e := os.ReadDir(root)
		if e != nil || len(items) != 1 || items[0].Name() != "unrelated" || read(keep) != "untouched" {
			t.Fatal("trial cleanup", items, e)
		}
	}
	ip := net.ParseIP("127.0.0.1")
	busy, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer busy.Close()
	_, port, _ := net.SplitHostPort(busy.Addr().String())
	if e = p.serveTrial(root, ip, port, 100*time.Millisecond, io.Discard); e == nil {
		t.Fatal("conflicting port accepted")
	}
	check()
	if e = p.serveTrial(root, ip, "0", 150*time.Millisecond, io.Discard); e != nil {
		t.Fatal(e)
	}
	check()
	empty := trialPanel(t, &panel{base: t.TempDir()})
	if e = empty.serveTrial(root, ip, "0", 150*time.Millisecond, io.Discard); e == nil {
		t.Fatal("no live files")
	}
	check()
}
