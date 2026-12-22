package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tidwall/jsonc"
	"go.yaml.in/yaml/v3"
)

// Only allow checks for a port advertised by a recognized proxy in a feed.
// No subscription URLs, passwords or proxy credentials are cached here.
type feedEndpoint struct {
	Host string
	Port int
}
type endpointList map[[32]byte]bool
type feedTicket struct {
	token   string
	allowed endpointList
}
type feedChecks struct {
	mu      sync.Mutex
	running sync.Mutex
	tickets []feedTicket
}

func (ep feedEndpoint) key() [32]byte {
	return sha256.Sum256([]byte(net.JoinHostPort(strings.ToLower(strings.Trim(ep.Host, "[]")), strconv.Itoa(ep.Port))))
}
func (ep feedEndpoint) valid() bool {
	return ep.Port > 0 && ep.Port <= 65535 && len(ep.Host) > 0 && len(ep.Host) <= 253 && !strings.ContainsAny(ep.Host, "/\\@ \n\t\r%#?")
}
func feedBase64(s string) string {
	s = strings.NewReplacer("-", "+", "_", "/", " ", "", "\t", "").Replace(s)
	b, e := base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "="))
	if e != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
func (out endpointList) add(host string, port any) {
	n := 0
	switch v := port.(type) {
	case string:
		n, _ = strconv.Atoi(v)
	case int:
		n = v
	case float64:
		if float64(int(v)) == v {
			n = int(v)
		}
	}
	ep := feedEndpoint{host, n}
	if ep.valid() && len(out) < 1500 {
		out[ep.key()] = true
	}
}
func (out endpointList) link(line string) {
	line = strings.TrimSpace(line)
	if len(line) > 32768 {
		return
	}
	line = strings.Replace(line, "\\://", "://", 1)
	before, body, ok := strings.Cut(line, "://")
	if !ok {
		return
	}
	if i := strings.LastIndexAny(before, "|="); i >= 0 {
		before = strings.TrimSpace(before[i+1:])
	}
	body, _, _ = strings.Cut(body, "#")
	switch strings.ToLower(before) {
	case "vmess":
		var item obj
		if json.Unmarshal([]byte(feedBase64(body)), &item) == nil {
			out.profile(item, 1)
		}
		return
	case "ss":
		body, _, _ = strings.Cut(body, "?")
		if !strings.Contains(body, "@") {
			body = feedBase64(body)
		}
	case "vless", "trojan":
	default:
		return
	}
	u, err := url.Parse("proxy://" + body)
	if err == nil && u.User != nil && u.User.Username() != "" {
		out.add(u.Hostname(), u.Port())
	}
}
func (out endpointList) profile(v any, depth int) {
	if depth > 4 || len(out) >= 1500 {
		return
	}
	switch x := v.(type) {
	case string:
		out.link(x)
	case []any:
		for _, item := range x {
			out.profile(item, depth+1)
		}
	case obj:
		if x["outbounds"] != nil {
			out.profile(x["outbounds"], depth+1)
			return
		}
		if x["proxies"] != nil {
			out.profile(x["proxies"], depth+1)
			return
		}
		kind, _ := x["protocol"].(string)
		if kind == "" {
			if host, _ := x["add"].(string); host != "" && x["id"] != nil {
				out.add(host, x["port"])
				return
			}
			kind, _ = x["type"].(string)
		}
		switch kind {
		case "vless", "vmess", "shadowsocks", "ss", "trojan":
		default:
			return
		}
		if host, _ := x["server"].(string); host != "" {
			out.add(host, x["port"])
			return
		}
		s, _ := x["settings"].(obj)
		for _, k := range []string{"vnext", "servers"} {
			if items, _ := s[k].([]any); len(items) > 0 {
				s, _ = items[0].(obj)
				break
			}
		}
		h, _ := s["address"].(string)
		out.add(h, s["port"])
	}
}
func feedEndpoints(text string) endpointList {
	out := endpointList{}
	s := strings.TrimSpace(strings.TrimPrefix(text, "\uFEFF"))
	if !strings.ContainsAny(s, ":{[") {
		s = feedBase64(s)
	}
	if strings.HasPrefix(s, "[") || strings.HasPrefix(s, "{") {
		var root any
		if json.Unmarshal(jsonc.ToJSON([]byte(s)), &root) == nil {
			out.profile(root, 0)
		}
	} else if strings.Contains(s, "proxies:") || strings.Contains(s, "outbounds:") || !strings.Contains(s, "://") {
		var root any
		if yaml.Unmarshal([]byte(s), &root) == nil {
			out.profile(root, 0)
		}
	} else {
		for _, link := range strings.Split(s, "\n") {
			out.link(link)
		}
	}
	return out
}
func (p *panel) feedResult(d feedData, body bool) obj {
	result := d.public(body)
	ticket := feedTicket{random(18), feedEndpoints(d.Text)}
	if len(ticket.allowed) == 0 {
		return result
	}
	checks := &p.checks
	checks.mu.Lock()
	defer checks.mu.Unlock()
	checks.tickets = append([]feedTicket{ticket}, checks.tickets...)
	if len(checks.tickets) > 8 {
		checks.tickets = checks.tickets[:8:8]
	}
	result["ticket"] = ticket.token
	return result
}
func (c *feedChecks) permitted(ticket string) endpointList {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, t := range c.tickets {
		if t.token == ticket {
			return t.allowed
		}
	}
	return nil
}
func (c *feedChecks) measure(q request) (any, error) {
	if !c.running.TryLock() {
		return nil, errors.New("Уже идёт проверка пинга")
	}
	defer c.running.Unlock()
	allowed := c.permitted(q.Ticket)
	if allowed == nil {
		return nil, errors.New("Для проверки откройте подписку заново или обновите её")
	}
	if len(q.Endpoints) == 0 || len(q.Endpoints) > 4 {
		return nil, errors.New("Проверьте выбор серверов")
	}
	delays := make([]int, len(q.Endpoints))
	var wg sync.WaitGroup
	for i, ep := range q.Endpoints {
		if !ep.valid() || !allowed[ep.key()] {
			delays[i] = -2
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			delays[i] = endpointDelay(ctx, ep, feedLookup, (&net.Dialer{}).DialContext)
		}()
	}
	wg.Wait()
	return obj{"delays": delays}, nil
}

type lookupHost func(context.Context, string, string) ([]netip.Addr, error)
type connectHost func(context.Context, string, string) (net.Conn, error)

// Measure only the TCP handshake, excluding name resolution. Never write to
// the socket or read banners. Connect to the exact public IP we validated.
func endpointDelay(ctx context.Context, ep feedEndpoint, lookup lookupHost, dial connectHost) int {
	ips, e := lookup(ctx, "ip", ep.Host)
	if e != nil {
		return -1
	}
	delay := -2
	for _, ip := range ips {
		if !publicFeedIP(ip) {
			continue
		}
		delay = -1
		addr := net.JoinHostPort(ip.Unmap().String(), strconv.Itoa(ep.Port))
		attempt, stop := context.WithTimeout(ctx, 2*time.Second)
		start := time.Now()
		conn, err := dial(attempt, "tcp", addr)
		ms := time.Since(start).Round(time.Millisecond).Milliseconds()
		stop()
		if err == nil {
			conn.Close()
			return max(1, int(ms))
		}
		if ctx.Err() != nil {
			break
		}
	}
	return delay
}
