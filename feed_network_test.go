package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"testing"
)

func TestFeedConnectionFallback(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS.ServerName != "example.com" || r.Host != "example.com:2096" {
			t.Error("wrong TLS host")
		}
		if r.Header.Get("Referer") != "" {
			t.Error("private path in referer")
		}
		switch r.URL.Path {
		case "/deny":
			http.Redirect(w, r, "https://other.invalid/example", 302)
		case "/redirect":
			http.Redirect(w, r, "/ok", 302)
		default:
			fmt.Fprint(w, "sample-list")
		}
	}))
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	lookup := func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("2001:4860:4860::8888"), netip.MustParseAddr("1.1.1.1")}, nil
	}
	// No external network connections. The first path closes during TLS and
	// the second is mapped to the test process' own loopback listener.
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		switch addr {
		case "1.1.1.1:2096":
			a, b := net.Pipe()
			b.Close()
			return a, nil
		case "[2001:4860:4860::8888]:2096":
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		}
		t.Errorf("wrong endpoint %v", addr)
		return nil, io.EOF
	}
	client := feedClient()
	client.Transport.(*http.Transport).DialTLSContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return feedTLSConnection(ctx, network, addr, &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}, lookup, dial)
	}
	data, e := downloadFeed(client, "https://example.com:2096/redirect", "xray")
	if e != nil || data.Text != "sample-list" {
		t.Fatal(e)
	}
	if _, e = downloadFeed(client, "https://example.com:2096/deny", "xray"); !errors.Is(e, feedRedirect) {
		t.Fatal(e)
	}
}
func TestFeedErrorPrivacy(t *testing.T) {
	for _, c := range []struct {
		source      error
		stage, want string
	}{
		{&net.DNSError{IsTimeout: true}, "dns", "DNS_TIMEOUT"},
		{&net.DNSError{IsNotFound: true}, "http", "DNS"},
		{syscall.ECONNREFUSED, "tcp", "TCP_REFUSED"},
		{x509.UnknownAuthorityError{}, "tls", "TLS_CA"},
		{x509.HostnameError{}, "tls", "TLS_NAME"},
		{x509.CertificateInvalidError{Reason: x509.Expired}, "tls", "TLS_TIME"},
		{feedNotPublic, "http", "DNS_PRIVATE"},
		{io.EOF, "tls", "TLS"},
		{context.DeadlineExceeded, "tcp", "TCP_TIMEOUT"},
		{io.EOF, "http", "HTTP"},
	} {
		raw := &url.Error{Op: "GET", URL: "https://example.com/hidden-token", Err: c.source}
		err := classifyFeedError(raw, c.stage)
		if err.code != c.want || strings.Contains(err.Error(), "hidden-token") {
			t.Fatal(err)
		}
		var log strings.Builder
		p := panel{trial: true, trialLog: &log}
		p.feedEvent(err)
		if log.String() != "KF_FEED "+c.want+"\n" {
			t.Fatal("diagnostic output includes private data")
		}
	}
}
func TestFeedDNSFallback(t *testing.T) {
	servers := entwareDNS("# test\nnameserver 192.168.1.1\nnameserver ::1\nnameserver bad\n")
	if strings.Join(servers, ",") != "192.168.1.1:53,[::1]:53" {
		t.Fatal(servers)
	}
	timed := func(context.Context, string, string) ([]netip.Addr, error) { return nil, context.DeadlineExceeded }
	used := 0
	secondary := func(context.Context, string, string) ([]netip.Addr, error) {
		used++
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}
	local := func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("192.168.1.1")}, nil
	}
	for i, first := range []lookupHost{timed, local} {
		data, e := lookupWithFallback(context.Background(), "ip", "example.com", []lookupHost{first, secondary})
		if e != nil || len(data) != 1 || used != 1 || publicFeedIP(data[0]) != (i == 0) {
			t.Fatal(i, e)
		}
	}
}
