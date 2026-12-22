package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStudioPair(t *testing.T) {
	p := demoPanel(t)
	a, b := "04_outbounds.json", "05_routing.json"
	readData := func(f string) string {
		data, e := os.ReadFile(filepath.Join(p.dir("xray"), f))
		if e != nil {
			t.Fatal(e)
		}
		return string(data)
	}
	oldA, oldB := readData(a), readData(b)
	q := request{Core: "xray", File: a, Revision: sum([]byte(oldA)), Text: strings.ReplaceAll(oldA, "office", "server"), Pair: &linkedFile{File: b, Revision: sum([]byte(oldB)), Text: strings.ReplaceAll(oldB, "office", "server")}}
	if _, e := p.api("validate", q); e != nil {
		t.Fatal(e)
	}
	if readData(a) != oldA || readData(b) != oldB {
		t.Fatal("validation modified files")
	}
	ok := *q.Pair
	for _, fail := range []linkedFile{{File: b, Text: "{", Revision: ok.Revision}, {File: b, Text: ok.Text, Revision: "stale"}, {File: a, Text: ok.Text, Revision: q.Revision}, {File: "../other.json"}} {
		q.Pair = &fail
		if _, e := p.api("save", q); e == nil {
			t.Fatal("invalid pair accepted")
		}
		if readData(a) != oldA || readData(b) != oldB {
			t.Fatal("failed pair changed files")
		}
	}
	q.Pair = &ok
	n := len(p.backups())
	if _, e := p.api("save", q); e != nil {
		t.Fatal(e)
	}
	if readData(a) != q.Text || readData(b) != ok.Text || len(p.backups()) != n+2 {
		t.Fatal("pair or backups incorrect")
	}
	if _, e := p.api("save", q); e == nil {
		t.Fatal("outdated request")
	}
}
func TestStudioProfile(t *testing.T) {
	p := demoPanel(t)
	q := request{Core: "xray", File: "05_routing.json", ID: "mobile", Text: "{\"routing\":{\"rules\":[]}}"}
	if _, e := p.api("profileSave", q); e != nil {
		t.Fatal(e)
	}
	r, e := p.api("profileGet", q)
	if e != nil || r.(obj)["text"] != q.Text {
		t.Fatal("profile mismatch")
	}
	q.ID = "normal"
	if _, e := p.api("profileGet", q); e == nil {
		t.Fatal("profiles not separated")
	}
}
