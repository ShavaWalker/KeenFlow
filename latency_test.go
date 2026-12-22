package main

import (
	"context"
	"encoding/base64"
	"errors"
	"net"
	"net/netip"
	"testing"
)

func TestFeedEndpointRegistration(t *testing.T) {
	b64 := func(s string) string { return base64.RawStdEncoding.EncodeToString([]byte(s)) }
	lines := "vless://test@first.example.org:443?security=tls#title\nvmess\\://" + b64("{\"id\":\"demo\",\"add\":\"vm.example.org\",\"port\":80}") + "\nss://" + b64("aes-256-gcm:test") + "@second.example.org:8080"
	allowed := feedEndpoints(b64(lines))
	for _, ep := range []feedEndpoint{{"first.example.org", 443}, {"VM.example.org", 80}, {"second.example.org", 8080}} {
		if !allowed[ep.key()] {
			t.Fatal("missing", ep)
		}
	}
	if len(allowed) != 3 {
		t.Fatal("unexpected endpoints")
	}
	for _, s := range []string{"proxies:\n  - {type: trojan, server: a.example.org, port: 444}\n", "{\"outbounds\":[{\"protocol\":\"trojan\",\"settings\":{\"servers\":[{\"address\":\"a.example.org\",\"port\":444}]}}]}"} {
		if !feedEndpoints(s)[(feedEndpoint{"a.example.org", 444}).key()] {
			t.Fatal("profile")
		}
	}
	p := demoPanel(t)
	ticket := p.feedResult(feedData{Text: lines}, true)["ticket"].(string)
	q := request{Ticket: ticket, Endpoints: []feedEndpoint{{"first.example.org", 444}}}
	v, e := p.api("feedPing", q)
	if e != nil || v.(obj)["delays"].([]int)[0] != -2 {
		t.Fatal("port outside feed")
	}
	q.Ticket = "invalid"
	if _, e = p.api("feedPing", q); e == nil {
		t.Fatal("accepted invalid ticket")
	}
}
func TestFeedLatency(t *testing.T) {
	ctx := context.Background()
	ips := []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("::ffff:10.0.0.1")}
	lookup := func(context.Context, string, string) ([]netip.Addr, error) { return ips, nil }
	dials := 0
	ok := true
	// In-memory stand-in for a connection. No packets leave the test process.
	dial := func(_ context.Context, network, addr string) (net.Conn, error) {
		dials++
		if network != "tcp" || addr != "1.1.1.1:443" {
			t.Fatal(addr)
		}
		if !ok {
			return nil, errors.New("offline")
		}
		a, b := net.Pipe()
		b.Close()
		return a, nil
	}
	ep := feedEndpoint{"test.example.org", 443}
	if endpointDelay(ctx, ep, lookup, dial) != -2 || dials > 0 {
		t.Fatal("non-public endpoint")
	}
	ips = append(ips, netip.MustParseAddr("1.1.1.1"))
	if endpointDelay(ctx, ep, lookup, dial) <= 0 || dials != 1 {
		t.Fatal("online")
	}
	ok = false
	if endpointDelay(ctx, ep, lookup, dial) != -1 || dials != 2 {
		t.Fatal("offline")
	}
}
