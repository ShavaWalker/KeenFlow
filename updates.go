package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const panelVersion = "1.3.15"

var updateRepos = map[string]string{"panel": "ShavaWalker/KeenFlow", "xray": "XTLS/Xray-core", "mihomo": "MetaCubeX/mihomo"}
var releaseVersion = regexp.MustCompile(`^v?([0-9]+)\.([0-9]+)\.([0-9]+)(?:[-+][0-9A-Za-z.-]+)?$`)

type releaseAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}
type githubRelease struct {
	Tag        string         `json:"tag_name"`
	URL        string         `json:"html_url"`
	Draft      bool           `json:"draft"`
	Prerelease bool           `json:"prerelease"`
	Assets     []releaseAsset `json:"assets"`
}
type updateCacheEntry struct {
	release githubRelease
	err     error
	at      time.Time
}
type updateCache struct {
	mu      sync.Mutex
	entries map[string]updateCacheEntry
	forced  map[string]time.Time
}
type componentUpdate struct {
	Component  string `json:"component"`
	Current    string `json:"current"`
	Latest     string `json:"latest"`
	URL        string `json:"url"`
	Available  bool   `json:"available"`
	CanInstall bool   `json:"canInstall"`
	Message    string `json:"message"`
	Migration  bool   `json:"migration"`
}

func versionParts(s string) ([3]uint64, bool) {
	var n [3]uint64
	m := releaseVersion.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return n, false
	}
	for i := range n {
		v, err := strconv.ParseUint(m[i+1], 10, 32)
		if err != nil {
			return n, false
		}
		n[i] = v
	}
	return n, true
}
func newerVersion(latest, current string) bool {
	a, ok := versionParts(latest)
	if !ok {
		return false
	}
	b, ok := versionParts(current)
	if !ok {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}
func releaseAssetName(component, version, arch, mipsFloat string) string {
	if _, ok := versionParts(version); !ok {
		return ""
	}
	version = strings.TrimPrefix(version, "v")
	if component == "panel" {
		switch arch {
		case "arm64", "arm", "mips", "mipsle":
			return "KeenFlow-Keenetic-" + version + ".tar.gz"
		}
	}
	if component == "xray" {
		a := map[string]string{"arm64": "arm64-v8a", "arm": "arm32-v7a", "mips": "mips32", "mipsle": "mips32le"}[arch]
		if a != "" {
			return "Xray-linux-" + a + ".zip"
		}
	}
	if component == "mihomo" {
		a := map[string]string{"arm64": "arm64", "arm": "armv7"}[arch]
		if (arch == "mips" || arch == "mipsle") && (mipsFloat == "hardfloat" || mipsFloat == "softfloat") {
			a = arch + "-" + mipsFloat
		}
		if a != "" {
			return "mihomo-linux-" + a + "-v" + version + ".gz"
		}
	}
	return ""
}
func validDigest(s string) bool {
	if !strings.HasPrefix(s, "sha256:") {
		return false
	}
	b, err := hex.DecodeString(strings.TrimPrefix(s, "sha256:"))
	return err == nil && len(b) == 32
}
func assetFor(r githubRelease, component, arch, float string) (releaseAsset, bool) {
	name := releaseAssetName(component, r.Tag, arch, float)
	for _, a := range r.Assets {
		if a.Name == name && validDigest(a.Digest) && a.Size > 0 && a.Size <= maxUpdateDownload &&
			strings.HasPrefix(a.URL, "https://github.com/"+updateRepos[component]+"/releases/download/") {
			return a, true
		}
	}
	return releaseAsset{}, false
}
func fetchRelease(ctx context.Context, repo string) (githubRelease, error) {
	var r githubRelease
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+repo+"/releases/latest", nil)
	if err != nil {
		return r, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("User-Agent", "KeenFlow/"+panelVersion)
	resp, err := updateHTTPClient(8 * time.Second).Do(req)
	if err != nil {
		return r, errors.New("GitHub недоступен. Проверьте DNS и подключение роутера")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		return r, errors.New("GitHub ограничил частоту запросов. Повторите позже")
	}
	if resp.StatusCode != http.StatusOK {
		return r, fmt.Errorf("GitHub вернул HTTP %d", resp.StatusCode)
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&r); err != nil {
		return r, errors.New("Не удалось прочитать релиз GitHub")
	}
	if _, ok := versionParts(r.Tag); !ok || r.Draft || r.Prerelease {
		return r, errors.New("GitHub не вернул стабильную версию")
	}
	return r, nil
}
func (p *panel) releaseFor(component string) (githubRelease, error) {
	return p.releaseForCheck(component, false)
}

func useReleaseCache(c updateCacheEntry, lastForced, now time.Time, force bool) bool {
	if force {
		return !lastForced.IsZero() && now.Sub(lastForced) < 30*time.Second
	}
	ttl := 15 * time.Minute
	if c.err != nil {
		ttl = time.Minute
	}
	return now.Sub(c.at) < ttl
}

func (p *panel) releaseForCheck(component string, force bool) (githubRelease, error) {
	repo, ok := updateRepos[component]
	if !ok {
		return githubRelease{}, errors.New("Неизвестный компонент")
	}
	p.updates.mu.Lock()
	if p.updates.entries == nil {
		p.updates.entries = map[string]updateCacheEntry{}
	}
	if p.updates.forced == nil {
		p.updates.forced = map[string]time.Time{}
	}
	now := time.Now()
	if c, ok := p.updates.entries[component]; ok && useReleaseCache(c, p.updates.forced[component], now, force) {
		p.updates.mu.Unlock()
		return c.release, c.err
	}
	if force {
		p.updates.forced[component] = now
	}
	p.updates.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
	defer cancel()
	r, err := fetchRelease(ctx, repo)
	p.updates.mu.Lock()
	p.updates.entries[component] = updateCacheEntry{r, err, time.Now()}
	p.updates.mu.Unlock()
	return r, err
}
func (p *panel) installedVersion(component string) string {
	if component == "panel" {
		return panelVersion
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cores[component]
}
func (p *panel) updateCheck(force bool) (obj, error) {
	components := make([]componentUpdate, 3)
	var wg sync.WaitGroup
	for i, component := range []string{"panel", "xray", "mihomo"} {
		wg.Add(1)
		go func(i int, component string) {
			defer wg.Done()
			c := componentUpdate{Component: component, Current: p.installedVersion(component), URL: "https://github.com/" + updateRepos[component] + "/releases"}
			if p.demo {
				c.Message = "Демонстрационный режим"
				components[i] = c
				return
			}
			r, err := p.releaseForCheck(component, force)
			if err != nil {
				c.Message = err.Error()
				components[i] = c
				return
			}
			c.Latest = strings.TrimPrefix(r.Tag, "v")
			c.URL = "https://github.com/" + updateRepos[component] + "/releases/tag/" + r.Tag
			c.Available = c.Current != "" && newerVersion(c.Latest, c.Current)
			float := ""
			if component == "mihomo" {
				float = p.mipsFloat()
			}
			_, c.CanInstall = assetFor(r, component, runtime.GOARCH, float)
			c.CanInstall = c.CanInstall && c.Available && !p.trial
			switch {
			case c.Current == "":
				c.Message = "Не установлено"
			case c.Available && !c.CanInstall:
				c.Message = "Нет подходящего проверяемого архива или установка отключена"
			case !c.Available:
				c.Message = "Обновление не требуется"
			}
			if component == "xray" && c.Available {
				c.Migration, c.Message = p.xrayMigrationInfo()
			}
			components[i] = c
		}(i, component)
	}
	wg.Wait()
	return obj{"components": components, "job": p.updateJobStatus()}, nil
}
