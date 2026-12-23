package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func demoPanel(t *testing.T) *panel {
	t.Helper()
	dir := t.TempDir()
	p := &panel{base: filepath.Join(dir, "sample"), data: dir, demo: true, cores: map[string]string{}, selected: "xray"}
	if e := p.seed(); e != nil {
		t.Fatal(e)
	}
	p.identify()
	return p
}
func TestConfig(t *testing.T) {
	for _, q := range []request{{Core: "xray", File: "05_routing.json", Text: "{\n // example\n \"routing\":{\"rules\":[]}}"}, {Core: "mihomo", File: "config.yaml", Text: "mode: rule\nrules: [MATCH]\n"}} {
		t.Run(q.Core, func(t *testing.T) {
			p := demoPanel(t)
			path := filepath.Join(p.dir(q.Core), q.File)
			old, _ := os.ReadFile(path)
			q.Revision = sum(old)
			bad := q
			bad.Text = "[["
			if _, e := p.api("save", bad); e == nil {
				t.Fatal("invalid input saved")
			}
			b, _ := os.ReadFile(path)
			if string(b) != string(old) {
				t.Fatal("original changed")
			}
			if _, e := p.api("save", q); e != nil {
				t.Fatal(e)
			}
			if _, e := p.api("save", q); e == nil {
				t.Fatal("stale revision accepted")
			}
			b, _ = os.ReadFile(path)
			if string(b) != q.Text {
				t.Fatal("new data missing")
			}
			q.Revision = sum(b)
			for _, copy := range p.backups() {
				if copy.File == q.File {
					q.ID = copy.ID
					break
				}
			}
			if _, e := p.api("restore", q); e != nil {
				t.Fatal(e)
			}
			b, _ = os.ReadFile(path)
			if string(b) != string(old) {
				t.Fatal("restore failed")
			}
			for i := 0; i < 17; i++ {
				if _, e := p.api("snapshot", q); e != nil {
					t.Fatal(e)
				}
			}
			n := 0
			for _, copy := range p.backups() {
				if copy.File == q.File {
					n++
				}
			}
			if n != 15 {
				t.Fatalf("expected 15 copies, got %d", n)
			}
		})
	}
}
func TestFileAndService(t *testing.T) {
	p := demoPanel(t)
	if allowed("xray", "../other.json") || allowed("mihomo", "test.json") || allowed("other", "test.yaml") {
		t.Fatal("unexpected file")
	}
	for _, act := range []string{"stop", "start", "restart"} {
		if _, e := p.service(act); e != nil {
			t.Fatal(e)
		}
	}
	if p.running() != "xray" {
		t.Fatal("expected xray")
	}
	if _, e := p.service("other"); e == nil {
		t.Fatal("unknown action")
	}
	for _, period := range []string{"5", "15", "60"} {
		if len(p.status(period)["history"].([][5]float64)) != 100 {
			t.Fatal("data aggregation")
		}
	}
	p.demo = false
	q := request{Core: "xray", File: "04_outbounds.json", Text: "{}"}
	old, _ := os.ReadFile(filepath.Join(p.dir(q.Core), q.File))
	q.Revision = sum(old)
	if _, e := p.config("save", q); e == nil {
		t.Fatal("missing core did not block write")
	}
	b, _ := os.ReadFile(filepath.Join(p.dir(q.Core), q.File))
	if string(b) != string(old) {
		t.Fatal("unexpected change")
	}
}
func TestLoginLogout(t *testing.T) {
	p := &panel{data: t.TempDir(), password: sum([]byte("test-password")), sessions: map[string]time.Time{}}
	h := p.handler("https", "192.168.1.1", "8787")
	const base = "https://192.168.1.1:8787"
	var cookie *http.Cookie
	call := func(op, origin string, want int) {
		req := httptest.NewRequest("POST", base+"/api/"+op, strings.NewReader(`{"password":"test-password"}`))
		req.Header.Set("X-KeenFlow", "1")
		req.Header.Set("Origin", origin)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s: %d != %d %s", op, w.Code, want, w.Body.String())
		}
		if op == "login" {
			cookie = w.Result().Cookies()[0]
			if !cookie.Secure || !cookie.HttpOnly {
				t.Fatal("flags")
			}
		}
	}
	call("files", base, 401)
	call("login", base, 200)
	call("files", base, 200)
	call("files", "", 403)
	call("logout", base, 200)
	call("files", base, 401)
}
func TestChangePassword(t *testing.T) {
	dir := t.TempDir()
	p := &panel{data: dir, password: sum([]byte("old-password")), sessions: map[string]time.Time{}}
	if _, e := p.api("changePassword", request{NewPassword: "short"}); e == nil {
		t.Fatal("short password change unexpectedly succeeded")
	}
	if _, e := p.api("changePassword", request{NewPassword: "new-password-123"}); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(filepath.Join(dir, "access.sha256"))
	if e != nil || string(b) != sum([]byte("new-password-123")) || p.password != string(b) {
		t.Fatal("password hash was not persisted")
	}
}
func TestCertificate(t *testing.T) {
	dir := t.TempDir()
	ip := net.ParseIP("192.168.1.1")
	cert, e := certificate(dir, ip)
	if e != nil {
		t.Fatal(e)
	}
	again, e := certificate(dir, ip)
	if e != nil || sum(cert.Certificate[0]) != sum(again.Certificate[0]) {
		t.Fatal("certificate changed")
	}
}
