package main

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const maxFeed = 1536 * 1024

type feedUsage struct{ Upload, Download, Total, Expire uint64 }
type feedData struct {
	ID, Name, URL, Text string
	Usage               feedUsage
	Updated             int64
}

func (d feedData) public(body bool) obj {
	u, _ := url.Parse(d.URL)
	host := ""
	if u != nil {
		host = u.Hostname()
	}
	r := obj{"id": d.ID, "name": d.Name, "host": host, "usage": d.Usage, "updated": d.Updated, "revision": sum([]byte(d.Text))}
	if body {
		r["text"] = d.Text
	}
	return r
}
func feedHeaders(h http.Header) (string, feedUsage) {
	title := strings.TrimSpace(h.Get("Profile-Title"))
	if strings.HasPrefix(strings.ToLower(title), "base64:") {
		raw := strings.TrimRight(title[7:], "=")
		b, e := base64.RawStdEncoding.DecodeString(raw)
		if e != nil {
			b, _ = base64.RawURLEncoding.DecodeString(raw)
		}
		title = string(b)
	}
	if !utf8.ValidString(title) || len(title) > 180 || strings.ContainsAny(title, "\r\n") {
		title = ""
	}
	var usage feedUsage
	for _, piece := range strings.Split(h.Get("Subscription-Userinfo"), ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(piece), "=")
		if !ok {
			continue
		}
		n, e := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
		if e != nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "upload":
			usage.Upload = n
		case "download":
			usage.Download = n
		case "total":
			usage.Total = n
		case "expire":
			usage.Expire = n
		}
	}
	return title, usage
}

var notPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
}

func publicFeedIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" {
		return false
	}
	if ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	for _, prefix := range notPublic {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}
func checkFeedURL(raw string) (*url.URL, error) {
	u, e := url.Parse(raw)
	if e != nil || len(raw) > 8192 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Opaque != "" || strings.ContainsAny(u.Hostname(), "%\\") {
		return nil, errors.New("Укажите HTTPS-ссылку на подписку без логина и пароля перед адресом")
	}
	if ip, e := netip.ParseAddr(u.Hostname()); e == nil && !publicFeedIP(ip) {
		return nil, errors.New("Нужен публичный адрес провайдера")
	}
	if u.Port() != "" {
		port, e := strconv.Atoi(u.Port())
		if e != nil || port < 1 || port > 65535 {
			return nil, errors.New("Проверьте порт подписки")
		}
	}
	u.Fragment = ""
	return u, nil
}

func feedClient() *http.Client {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: providerRoots()}
	transport := &http.Transport{
		DialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return feedTLSConnection(ctx, network, addr, cfg, feedLookup, (&net.Dialer{}).DialContext)
		},
		DialContext:       func(context.Context, string, string) (net.Conn, error) { return nil, feedRedirect },
		DisableKeepAlives: true, MaxResponseHeaderBytes: 32768, ResponseHeaderTimeout: 12 * time.Second,
	}
	return &http.Client{Timeout: 28 * time.Second, Transport: transport, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 3 {
			return feedLoop
		}
		if _, err := checkFeedURL(r.URL.String()); err != nil || feedOrigin(via[0].URL) != feedOrigin(r.URL) {
			return feedRedirect
		}
		r.Header.Del("Referer")
		return nil
	}}
}
func downloadFeed(client *http.Client, raw, core string) (feedData, error) {
	var data feedData
	u, e := checkFeedURL(raw)
	if e != nil {
		return data, e
	}
	req, e := http.NewRequest(http.MethodGet, u.String(), nil)
	if e != nil {
		return data, errors.New("Проверьте адрес подписки")
	}
	agent := "KeenFlow/1.3.2 (compatible; v2rayN)"
	if core == "mihomo" {
		agent = "KeenFlow/1.3.2 (compatible; Clash.Meta; Mihomo)"
	}
	req.Header.Set("User-Agent", agent)
	req.Header.Set("Accept", "text/plain, application/yaml, application/json, */*;q=0.1")
	resp, e := client.Do(req)
	if e != nil {
		return data, classifyFeedError(e, "http")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return data, &feedFailure{fmt.Sprintf("HTTP_%d", resp.StatusCode), fmt.Sprintf("Подписка вернула HTTP %d. Проверьте адрес и срок действия", resp.StatusCode)}
	}
	if resp.ContentLength > maxFeed {
		return data, errors.New("Размер подписки превышает 1,5 МиБ")
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, maxFeed+1))
	if e != nil {
		return data, classifyFeedError(e, "http")
	}
	if len(b) > maxFeed || !utf8.Valid(b) {
		return data, errors.New("Нужна текстовая подписка до 1,5 МиБ")
	}
	data.Text = strings.TrimSpace(strings.TrimPrefix(string(b), "\uFEFF"))
	if data.Text == "" || strings.HasPrefix(data.Text, "<") {
		return feedData{}, errors.New("Провайдер вернул пустой ответ или веб-страницу. Скопируйте ссылку для клиента")
	}
	data.Name, data.Usage = feedHeaders(resp.Header)
	data.URL = u.String()
	data.Updated = time.Now().Unix()
	return data, nil
}

var feedID = regexp.MustCompile("^[A-Za-z0-9_-]{20}$")

func (p *panel) feedPath(id string) string { return filepath.Join(p.data, "subscriptions", id+".json") }
func (p *panel) readFeed(id string) (feedData, error) {
	var d feedData
	bad := errors.New("Подписка не найдена")
	if !feedID.MatchString(id) {
		return d, bad
	}
	path := p.feedPath(id)
	if fi, e := os.Lstat(path); e != nil || !fi.Mode().IsRegular() || fi.Size() > 10<<20 {
		return d, bad
	}
	b, e := os.ReadFile(path)
	if e != nil || json.Unmarshal(b, &d) != nil || d.ID != id {
		return d, bad
	}
	return d, nil
}
func (p *panel) feedAPI(op string, q request) (any, error) {
	if !p.feedMu.TryLock() {
		return nil, errors.New("Подождите, загружается подписка")
	}
	defer p.feedMu.Unlock()
	if op == "feedList" {
		list := []obj{}
		if !p.demo {
			entries, _ := os.ReadDir(filepath.Join(p.data, "subscriptions"))
			for _, f := range entries {
				if !strings.HasSuffix(f.Name(), ".json") {
					continue
				}
				if item, e := p.readFeed(strings.TrimSuffix(f.Name(), ".json")); e == nil {
					list = append(list, item.public(false))
				}
			}
		}
		return list, nil
	}
	if p.demo && (q.ID != "" || op != "feedFetch") {
		return nil, errors.New("В демоверсии подписки хранятся только в открытой вкладке")
	}
	var current feedData
	if q.ID != "" {
		var e error
		current, e = p.readFeed(q.ID)
		if e != nil {
			return nil, e
		}
		if op == "feedOpen" {
			return p.feedResult(current, true), nil
		}
		if q.Revision != sum([]byte(current.Text)) {
			return nil, errors.New("Подписка изменена в другой вкладке. Откройте её заново")
		}
		if op == "feedDelete" {
			if e = os.Remove(p.feedPath(q.ID)); e != nil {
				return nil, e
			}
			p.add("info", "KeenFlow", "Подписка удалена из панели")
			return obj{"ok": true}, nil
		}
		q.URL = current.URL
	}
	if op == "feedFetch" {
		d, e := downloadFeed(feedClient(), q.URL, q.Core)
		p.feedEvent(e)
		if e != nil {
			return nil, e
		}
		return p.feedResult(d, true), nil
	}
	if op != "feedSave" || len(q.Text) > maxFeed || strings.TrimSpace(q.Text) == "" || len(q.Name) > 180 || strings.TrimSpace(q.Name) == "" {
		return nil, errors.New("Проверьте название и содержимое подписки")
	}
	// Commit only after the browser parsed a non-empty feed. A failed
	// refresh must leave the previous list and all active configs intact.
	if q.URL != "" {
		u, e := checkFeedURL(q.URL)
		if e != nil {
			return nil, e
		}
		q.URL = u.String()
	}
	if q.ID == "" {
		q.ID = random(15)
	}
	d := feedData{ID: q.ID, URL: q.URL, Text: q.Text, Name: strings.TrimSpace(q.Name), Updated: time.Now().Unix(), Usage: q.Usage}
	path := p.feedPath(d.ID)
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return nil, e
	}
	b, e := json.Marshal(d)
	if e != nil {
		return nil, e
	}
	if e = atomic(path, b, 0600); e != nil {
		return nil, e
	}
	if p.trial && p.trialLog != nil {
		fmt.Fprintln(p.trialLog, "KF_FEED SAVED")
	}
	p.add("success", "KeenFlow", "Обновлён список серверов подписки")
	return p.feedResult(d, false), nil
}
