package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func applyFixture(t *testing.T) (*panel, request, []byte) {
	p := demoPanel(t)
	p.demoCore = "xray"
	name := "05_routing.json"
	old, err := readFile(filepath.Join(p.dir("xray"), name))
	if err != nil {
		t.Fatal(err)
	}
	return p, request{Core: "xray", File: name, Text: `{"routing":{"rules":[]}}`, Revision: sum(old), Source: p.xraySignature()}, old
}
func TestApplyXrayConnection(t *testing.T) {
	t.Run("save restart and verify receipt", func(t *testing.T) {
		p, q, _ := applyFixture(t)
		calls := 0
		if _, err := p.applyXrayConnection(q, func() error { calls++; return nil }); err != nil {
			t.Fatal(err)
		}
		if calls != 1 || p.xrayConnectionStatus()["applied"] != true {
			t.Fatal("not applied")
		}
		// Editing any fragment invalidates the applied status.
		if err := os.WriteFile(filepath.Join(p.dir("xray"), "99_extra.json"), []byte(`{}`), 0600); err != nil {
			t.Fatal(err)
		}
		if p.xrayConnectionStatus()["applied"] != false {
			t.Fatal("stale active status")
		}
	})
	t.Run("already saved still restarts", func(t *testing.T) {
		p, q, old := applyFixture(t)
		q.Text = string(old)
		calls := 0
		if _, err := p.applyXrayConnection(q, func() error { calls++; return nil }); err != nil {
			t.Fatal(err)
		}
		if calls != 1 {
			t.Fatal("saved choice was not restarted")
		}
	})
	t.Run("failed restart restores previous file", func(t *testing.T) {
		p, q, old := applyFixture(t)
		calls := 0
		_, err := p.applyXrayConnection(q, func() error {
			calls++
			if calls == 1 {
				return errors.New("failed")
			}
			return nil
		})
		got, _ := readFile(filepath.Join(p.dir("xray"), q.File))
		if err == nil || calls != 2 || string(got) != string(old) {
			t.Fatal("rollback failed", err, calls)
		}
	})
	t.Run("external edit is not overwritten on rollback", func(t *testing.T) {
		p, q, _ := applyFixture(t)
		calls := 0
		_, err := p.applyXrayConnection(q, func() error {
			calls++
			_ = os.WriteFile(filepath.Join(p.dir("xray"), q.File), []byte(`{}`), 0600)
			return errors.New("failed")
		})
		got, _ := readFile(filepath.Join(p.dir("xray"), q.File))
		if err == nil || calls != 1 || string(got) != "{}" {
			t.Fatal("external edit lost")
		}
	})
	for _, mode := range []string{"revision", "signature", "syntax", "inactive", "trial"} {
		t.Run("reject "+mode, func(t *testing.T) {
			p, q, old := applyFixture(t)
			switch mode {
			case "revision":
				q.Revision = "stale"
			case "signature":
				q.Source = "stale"
			case "syntax":
				q.Text = "[["
			case "inactive":
				p.demoCore = "mihomo"
			case "trial":
				p.trial = true
			}
			called := false
			_, err := p.applyXrayConnection(q, func() error { called = true; return nil })
			if err == nil || called {
				t.Fatal("unsafe apply accepted")
			}
			p.trial = false
			got, _ := readFile(filepath.Join(p.dir("xray"), q.File))
			if string(got) != string(old) {
				t.Fatal("original changed")
			}
		})
	}
}

func TestApplyXrayBundleRollsBackBothFiles(t *testing.T) {
	p := demoPanel(t)
	p.demoCore = "xray"
	outFile, routeFile := "04_outbounds.json", "05_routing.json"
	outPath, routePath := filepath.Join(p.dir("xray"), outFile), filepath.Join(p.dir("xray"), routeFile)
	outOld, _ := readFile(outPath)
	routeOld, _ := readFile(routePath)
	q := request{Core: "xray", File: outFile, Text: `{"outbounds":[{"tag":"new","protocol":"freedom"}]}`, Revision: sum(outOld), Source: p.xraySignature(), Pair: &linkedFile{File: routeFile, Text: `{"routing":{"rules":[]}}`, Revision: sum(routeOld)}}
	calls := 0
	if _, err := p.applyXrayBundle(q, func() error {
		calls++
		if calls == 1 {
			return errors.New("failed")
		}
		return nil
	}); err == nil || calls != 2 {
		t.Fatal("bundle rollback was not attempted", err, calls)
	}
	gotOut, _ := readFile(outPath)
	gotRoute, _ := readFile(routePath)
	if string(gotOut) != string(outOld) || string(gotRoute) != string(routeOld) {
		t.Fatal("bundle rollback did not restore both files")
	}
}
