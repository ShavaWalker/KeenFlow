package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDNSServers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resolv.conf")
	if err := os.WriteFile(path, []byte("nameserver 192.168.1.91\nnameserver 192.168.1.91 # duplicate\nnameserver invalid\nnameserver 1.1.1.1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got := dnsServers(path)
	want := []string{"192.168.1.91", "1.1.1.1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestDemoDNSDiagnostics(t *testing.T) {
	p := demoPanel(t)
	r, err := p.dnsDiagnostics()
	if err != nil || r["status"] != "ok" {
		t.Fatalf("diagnostics failed: %v, %v", r, err)
	}
}
func TestDemoMihomoLive(t *testing.T) {
	p := demoPanel(t)
	r, err := p.mihomoLive()
	if err != nil || r["available"] != true || r["connectionCount"] != 1 {
		t.Fatalf("live API failed: %v, %v", r, err)
	}
}
