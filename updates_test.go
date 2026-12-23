package main

import (
	"archive/zip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestReleaseCacheRefresh(t *testing.T) {
	now := time.Now()
	entry := updateCacheEntry{at: now.Add(-time.Minute)}
	if !useReleaseCache(entry, time.Time{}, now, false) {
		t.Fatal("automatic checks should reuse a fresh release")
	}
	if useReleaseCache(entry, time.Time{}, now, true) {
		t.Fatal("manual checks must bypass the automatic cache")
	}
	if !useReleaseCache(entry, now.Add(-10*time.Second), now, true) || useReleaseCache(entry, now.Add(-31*time.Second), now, true) {
		t.Fatal("manual checks must respect the refresh cooldown")
	}
	entry.err = fmt.Errorf("unavailable")
	entry.at = now.Add(-2 * time.Minute)
	if useReleaseCache(entry, time.Time{}, now, false) {
		t.Fatal("failed checks should expire after one minute")
	}
}

func TestUpdateVersionsAndAssets(t *testing.T) {
	for _, tc := range []struct {
		latest, current string
		newer           bool
	}{
		{"v26.12.22", "26.11.9", true}, {"1.10.0", "1.9.99", true},
		{"1.0.0", "1.0.0", false}, {"1.0.0", "2.0.0", false}, {"bad", "1.0.0", false},
	} {
		if newerVersion(tc.latest, tc.current) != tc.newer {
			t.Errorf("%s / %s", tc.latest, tc.current)
		}
	}
	if got := releaseAssetName("mihomo", "v1.19.35", "mipsle", "softfloat"); got != "mihomo-linux-mipsle-softfloat-v1.19.35.gz" {
		t.Fatal(got)
	}
	if releaseAssetName("mihomo", "v1.19.35", "mips", "") != "" {
		t.Fatal("MIPS ABI must be known")
	}
	a := releaseAsset{Name: "Xray-linux-arm64-v8a.zip", URL: "https://github.com/XTLS/Xray-core/releases/download/v1/a.zip", Size: 10, Digest: "sha256:" + strings.Repeat("a", 64)}
	r := githubRelease{Tag: "v1.0.0", Assets: []releaseAsset{a}}
	if _, ok := assetFor(r, "xray", "arm64", ""); !ok {
		t.Fatal("valid asset rejected")
	}
	r.Assets[0].Digest = ""
	if _, ok := assetFor(r, "xray", "arm64", ""); ok {
		t.Fatal("unverified asset accepted")
	}
}

func TestUpdateSnapshotAndReplacement(t *testing.T) {
	root := t.TempDir()
	p := &panel{base: filepath.Join(root, "opt"), data: filepath.Join(root, "data")}
	for _, dir := range []string{p.dir("xray"), p.dir("mihomo"), p.data, filepath.Join(p.base, "sbin")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		filepath.Join(p.dir("xray"), "01_log.json"): "{}", filepath.Join(p.dir("mihomo"), "config.yaml"): "",
		filepath.Join(p.base, "sbin", "xray"): "old", filepath.Join(p.data, "iface"): "",
	} {
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(p.base, "sbin", "xray")
	id := "0000000000000000001-abcdefgh"
	backup, err := p.snapshotUpdate(id, "xray", target, "", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	var meta updateSnapshot
	if err = readUpdateJSON(filepath.Join(backup, "manifest.json"), &meta); err != nil || meta.ID != id {
		t.Fatal("invalid manifest", err)
	}
	if h, err := fileHash(filepath.Join(backup, "binary")); err != nil || h != meta.SHA256 {
		t.Fatal("invalid snapshot hash")
	}
	src := filepath.Join(root, "new")
	if err = os.WriteFile(src, []byte("new"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = replaceUpdateFile(src, target); err != nil {
		t.Fatal(err)
	}
	if err = replaceUpdateFile(filepath.Join(backup, "binary"), target); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "old" {
		t.Fatal("rollback failed")
	}
	if _, err = p.snapshotUpdate("../bad", "xray", target, "", "1.0.0"); err == nil {
		t.Fatal("unsafe ID accepted")
	}
}

func TestUpdateExtractRejectsUnexpectedFiles(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "bad.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	w, err := z.Create("../xray")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("bad"))
	_ = z.Close()
	_ = f.Close()
	if err := extractBinary(path, filepath.Join(root, "out"), "xray", "arm64"); err == nil {
		t.Fatal("unsafe archive accepted")
	}
}

func TestXrayMigration(t *testing.T) {
	raw := []byte("{\n // keep this comment\n \"outbounds\": [{\"protocol\":\"vless\",\"settings\":{\"vnext\":[{\"address\":\"example.org\",\"port\":443,\"users\":[{\"id\":\"test\",\"encryption\":\"none\"}]}]}}]\n}")
	out, changed, err := migrateXrayJSON(raw)
	if err != nil || !changed || !strings.Contains(string(out), "// keep this comment") || strings.Contains(string(out), `"vnext"`) || !strings.Contains(string(out), `"id": "test"`) {
		t.Fatal("migration failed", err)
	}
	unsafe := []byte(`{"outbounds":[{"protocol":"vless","settings":{"vnext":[{"address":"example.org","users":[{"id":"a"},{"id":"b"}]}]}}]}`)
	if _, _, err = migrateXrayJSON(unsafe); err == nil {
		t.Fatal("multiple users accepted")
	}
	comment := []byte("{\"outbounds\":[{\"protocol\":\"vless\",\"settings\":{ // keep\n \"vnext\":[{\"address\":\"a\",\"users\":[{\"id\":\"b\"}]}]}}]}")
	if _, _, err = migrateXrayJSON(comment); err == nil {
		t.Fatal("comment loss accepted")
	}
}

func TestUpdatePanelRollbackSandbox(t *testing.T) {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		t.Skip("Linux root sandbox required")
	}
	root := t.TempDir()
	p := &panel{base: filepath.Join(root, "opt"), data: filepath.Join(root, "data")}
	id := "0000000000000000001-abcdefgh"
	target := filepath.Join(p.base, "sbin", "keenflow")
	init := filepath.Join(p.base, "etc", "init.d", "S99keenflow")
	backup := filepath.Join(p.data, "update-backups", id)
	work := filepath.Join(p.data, "update-work", id)
	for _, d := range []string{filepath.Dir(target), filepath.Dir(init), backup, work} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	script := fmt.Sprintf("#!/bin/sh\nbin=%s\ncase \"$1\" in stop) exit 0;; start) [ \"$(cat \"$bin\")\" = old ];; *) exit 1;; esac\n", target)
	for path, content := range map[string]string{
		target: "old", init: script, filepath.Join(backup, "binary"): "old", filepath.Join(work, "binary"): "new",
	} {
		if err := os.WriteFile(path, []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer server.Close()
	oldHash, _ := fileHash(target)
	newHash, _ := fileHash(filepath.Join(work, "binary"))
	plan := updatePlan{ID: id, Component: "panel", Version: "2.0.0", Current: "1.0.0", Target: target, Init: init,
		Listen: strings.TrimPrefix(server.URL, "http://"), BackupHash: oldHash, CandidateHash: newHash}
	meta := updateSnapshot{ID: id, Component: "panel", Target: target, SHA256: oldHash}
	if err := writeUpdateJSON(filepath.Join(backup, "manifest.json"), meta); err != nil {
		t.Fatal(err)
	}
	if err := p.validatePlan(plan); err != nil {
		t.Fatal(err)
	}
	touched, err := p.installPlan(plan)
	if !touched || err == nil {
		t.Fatal("expected failed startup")
	}
	if err := p.rollbackPlan(plan); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "old" {
		t.Fatal("previous binary not restored")
	}
}

// Runs only when explicitly invoked on the router. No service is stopped or started.
func TestRouterUpdateReadOnly(t *testing.T) {
	if os.Getenv("KEENFLOW_ROUTER_UPDATE_TEST") != "1" || runtime.GOOS != "linux" {
		t.Skip("router integration disabled")
	}
	p := &panel{base: "/opt", data: t.TempDir(), cores: map[string]string{}}
	p.identify()
	for _, component := range []string{"panel", "xray", "mihomo"} {
		r, err := p.releaseFor(component)
		if err != nil {
			t.Fatalf("%s metadata: %v", component, err)
		}
		float := ""
		if component == "mihomo" {
			float = p.mipsFloat()
		}
		if _, ok := assetFor(r, component, runtime.GOARCH, float); !ok {
			t.Fatalf("%s has no verified asset", component)
		}
		t.Logf("%s release %s", component, r.Tag)
	}
	r, _ := p.releaseFor("xray")
	a, _ := assetFor(r, "xray", runtime.GOARCH, "")
	archive := filepath.Join(p.data, "xray.zip")
	if err := downloadAsset(a, archive); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(p.data, "xray")
	if err := extractBinary(archive, binary, "xray", runtime.GOARCH); err != nil {
		t.Fatal(err)
	}
	if err := checkELF(binary, runtime.GOARCH); err != nil {
		t.Fatal(err)
	}
	changes, stage, err := p.stageXrayMigration(p.data)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) == 0 {
		t.Fatal("expected legacy configuration")
	}
	if _, err = p.run(35, "xray", "run", "-test", "-confdir", stage); err != nil {
		t.Fatal("current Xray rejected migrated config")
	}
	if err = p.validateUpdateBinary(binary, "xray", r.Tag, stage); err != nil {
		t.Fatal(err)
	}
	if _, err := p.snapshotUpdate("0000000000000000001-abcdefgh", "xray", p.program("xray"), "", p.cores["xray"]); err != nil {
		t.Fatal(err)
	}
}

func TestRouterMihomoReadOnly(t *testing.T) {
	if os.Getenv("KEENFLOW_ROUTER_UPDATE_TEST") != "1" || runtime.GOOS != "linux" {
		t.Skip("router integration disabled")
	}
	p := &panel{base: "/opt", data: t.TempDir()}
	r, err := p.releaseFor("mihomo")
	if err != nil {
		t.Fatal(err)
	}
	a, ok := assetFor(r, "mihomo", runtime.GOARCH, p.mipsFloat())
	if !ok {
		t.Fatal("no verified asset")
	}
	archive := filepath.Join(p.data, "mihomo.gz")
	if err = downloadAsset(a, archive); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(p.data, "mihomo")
	if err = extractBinary(archive, binary, "mihomo", runtime.GOARCH); err != nil {
		t.Fatal(err)
	}
	if err = checkELF(binary, runtime.GOARCH); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(p.data, "config")
	if err = p.stageMihomoCheck(config); err != nil {
		t.Fatal(err)
	}
	if err = p.validateUpdateBinary(binary, "mihomo", r.Tag, config); err != nil {
		t.Fatal(err)
	}
}
