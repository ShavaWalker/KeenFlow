package main

import (
	"encoding/json"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSubscriptionStorage(t *testing.T) {
	p := demoPanel(t)
	file := filepath.Join(p.dir("xray"), "04_outbounds.json")
	before, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	q := request{URL: "https://sub.example.org/private-resource", Name: "Дом", Text: "first-private-list"}
	if _, e = p.api("feedSave", q); e == nil {
		t.Fatal("demo saved source")
	}
	p.demo = false
	call := func(op string, q request) any {
		t.Helper()
		out, err := p.api(op, q)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	status := call("feedSave", q).(obj)
	id := status["id"].(string)
	j, _ := json.Marshal(call("feedList", request{}))
	if strings.Contains(string(j), "private") || !strings.Contains(string(j), id) {
		t.Fatal("invalid feed list")
	}
	read := func() obj { return call("feedOpen", request{ID: id}).(obj) }
	data := read()
	if data["text"] != q.Text || data["url"] != nil {
		t.Fatal("invalid feed content")
	}
	q.ID = id
	q.Revision = data["revision"].(string)
	q.URL = ""
	q.Text = "new-list"
	next := call("feedSave", q).(obj)
	if next["host"] != "sub.example.org" {
		t.Fatal("lost refresh URL")
	}
	if _, err := p.api("feedDelete", q); err == nil {
		t.Fatal("accepted stale delete")
	}
	q.Revision = next["revision"].(string)
	q.Text = ""
	if _, err := p.api("feedSave", q); err == nil {
		t.Fatal("accepted empty refresh")
	}
	if read()["text"] != "new-list" {
		t.Fatal("lost previous feed")
	}
	call("feedDelete", q)
	if _, err := os.Stat(p.feedPath(id)); !os.IsNotExist(err) {
		t.Fatal("feed not deleted")
	}
	if _, err := p.api("feedOpen", request{ID: "../invalid"}); err == nil {
		t.Fatal("accepted invalid ID")
	}
	after, err := os.ReadFile(file)
	if err != nil || string(before) != string(after) {
		t.Fatal("changed proxy config")
	}
}

func TestFeedAddressAndHeaders(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.0.0.2", "::1", "fc00::1", "::ffff:192.168.10.11", "169.254.169.254", "100.64.1.1", "198.18.0.1", "2001:db8::1"} {
		if publicFeedIP(netip.MustParseAddr(s)) {
			t.Fatal(s)
		}
	}
	for _, raw := range []string{"http://example.org", "https://127.0.0.1", "https://[::1]/", "https://name:pass@example.org", "https://example.org:65536"} {
		if _, err := checkFeedURL(raw); err == nil {
			t.Fatal(raw)
		}
	}
	u, e := checkFeedURL("https://example.org:2096/list?q=1#title")
	if e != nil || u.Fragment != "" || u.RawQuery != "q=1" {
		t.Fatal("address")
	}
	h := http.Header{}
	h.Set("Profile-Title", "base64:VGVzdA==")
	h.Set("Subscription-Userinfo", "upload=120; download=789; total=1000; expire=1900000000")
	title, usage := feedHeaders(h)
	if title != "Test" || usage != (feedUsage{120, 789, 1000, 1900000000}) {
		t.Fatal("headers")
	}
}
