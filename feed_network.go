package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// Codes and messages are static. A url.Error may contain the entire secret
// subscription path, including any query string. Never print it.
type feedFailure struct{ code, message string }

func (e *feedFailure) Error() string { return e.message + " [" + e.code + "]" }

var (
	feedDNS       = &feedFailure{"DNS", "Не удалось определить адрес провайдера. Проверьте DNS роутера и /opt/etc/resolv.conf"}
	feedDNSTime   = &feedFailure{"DNS_TIMEOUT", "Нет ответа DNS. Проверьте настройки DNS роутера и Entware"}
	feedNotPublic = &feedFailure{"DNS_PRIVATE", "DNS вернул только локальные или служебные адреса. Проверьте локальные записи DNS и режим Fake-IP"}
	feedTimeout   = &feedFailure{"TCP_TIMEOUT", "Провайдер не ответил при подключении. Проверьте доступность адреса и порта с роутера"}
	feedRefused   = &feedFailure{"TCP_REFUSED", "Сервер отклонил подключение. Проверьте порт в ссылке и доступность сервера"}
	feedRoute     = &feedFailure{"NO_ROUTE", "С роутера нет маршрута до сервера подписки"}
	feedConnect   = &feedFailure{"TCP", "Не удалось подключиться к серверу подписки. Проверьте доступ с роутера"}
	feedTLS       = &feedFailure{"TLS", "Сервер прервал защищённое соединение. Уточните адрес и HTTPS-порт подписки"}
	feedTLSWait   = &feedFailure{"TLS_TIMEOUT", "Время ожидания TLS истекло. Сервер не завершил защищённое соединение"}
	feedCA        = &feedFailure{"TLS_CA", "Не найдена доверенная цепочка сертификатов. Проверьте пакет ca-bundle в Entware и сертификат провайдера"}
	feedCertTime  = &feedFailure{"TLS_TIME", "Срок сертификата не соответствует времени роутера. Проверьте дату и время"}
	feedCertHost  = &feedFailure{"TLS_NAME", "Сертификат выдан для другого имени. Проверьте домен ссылки"}
	feedCert      = &feedFailure{"TLS_CERT", "Не удалось подтвердить сертификат подписки. Проверьте дату и корневые сертификаты Entware"}
	feedRedirect  = &feedFailure{"REDIRECT", "Сервис перенаправил запрос на другой адрес или порт. Вставьте конечную HTTPS-ссылку на список серверов"}
	feedLoop      = &feedFailure{"REDIRECT_LIMIT", "Слишком много перенаправлений. Укажите конечную HTTPS-ссылку подписки"}
	feedWaiting   = &feedFailure{"HTTP_TIMEOUT", "Сервер не успел вернуть список. Повторите загрузку или импортируйте файл"}
	feedHTTP      = &feedFailure{"HTTP", "Сервер прервал передачу до получения ответа. Проверьте, что ссылка ведёт на список для клиента"}
)

func classifyFeedError(err error, stage string) *feedFailure {
	var failure *feedFailure
	if errors.As(err, &failure) {
		return failure
	}
	var ca x509.UnknownAuthorityError
	var roots x509.SystemRootsError
	var invalid x509.CertificateInvalidError
	var host x509.HostnameError
	var cert *tls.CertificateVerificationError
	switch {
	case errors.As(err, &ca), errors.As(err, &roots):
		return feedCA
	case errors.As(err, &host):
		return feedCertHost
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return feedCertTime
	case errors.As(err, &cert):
		return feedCert
	}
	var ne net.Error
	timeout := errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout())
	var dns *net.DNSError
	switch {
	case stage == "dns" || errors.As(err, &dns):
		if timeout {
			return feedDNSTime
		}
		return feedDNS
	case stage == "tcp":
		if timeout {
			return feedTimeout
		}
		if errors.Is(err, syscall.ECONNREFUSED) {
			return feedRefused
		}
		if errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) {
			return feedRoute
		}
		return feedConnect
	case stage == "tls":
		if timeout {
			return feedTLSWait
		}
		return feedTLS
	case timeout:
		return feedWaiting
	}
	return feedHTTP
}

func entwareDNS(config string) []string {
	var servers []string
	for _, line := range strings.Split(config, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != "nameserver" {
			continue
		}
		ip, e := netip.ParseAddr(f[1])
		if e != nil || ip.IsUnspecified() || ip.IsMulticast() {
			continue
		}
		servers = append(servers, net.JoinHostPort(ip.String(), "53"))
		if len(servers) >= 3 {
			break
		}
	}
	return servers
}

func lookupWithFallback(ctx context.Context, network, host string, lookups []lookupHost) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip}, nil
	}
	var last error
	for _, lookup := range lookups {
		if ctx.Err() != nil {
			return nil, classifyFeedError(ctx.Err(), "dns")
		}
		attempt, stop := context.WithTimeout(ctx, 3500*time.Millisecond)
		ips, err := lookup(attempt, network, host)
		stop()
		// Any DNS answer, including a private address, remains subject to
		// publicFeedIP. Do not retry denied destinations on another resolver.
		if err == nil && len(ips) > 0 {
			return ips, nil
		}
		last = err
		var dns *net.DNSError
		if errors.As(err, &dns) && dns.IsNotFound {
			break
		}
	}
	return nil, classifyFeedError(last, "dns")
}

func feedLookup(ctx context.Context, network, host string) ([]netip.Addr, error) {
	lookups := []lookupHost{net.DefaultResolver.LookupNetIP}
	if runtime.GOOS == "linux" {
		for _, server := range entwareDNS(read("/opt/etc/resolv.conf")) {
			resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, server)
			}}
			lookups = append(lookups, resolver.LookupNetIP)
		}
	}
	return lookupWithFallback(ctx, network, host, lookups)
}

func providerRoots() *x509.CertPool {
	if runtime.GOOS != "linux" {
		return nil
	}
	roots, err := x509.SystemCertPool()
	if err != nil || roots == nil {
		roots = x509.NewCertPool()
	}
	// Entware can provide either a bundle or individual CA certificates.
	for _, name := range []string{"certs/ca-certificates.crt", "cert.pem", "ca-bundle.crt", "certs/ca-bundle.crt"} {
		pem, err := os.ReadFile(filepath.Join("/opt/etc/ssl", name))
		if err == nil && roots.AppendCertsFromPEM(pem) {
			return roots
		}
	}
	entries, _ := os.ReadDir("/opt/etc/ssl/certs")
	for _, entry := range entries {
		if !(strings.HasSuffix(entry.Name(), ".crt") || strings.HasSuffix(entry.Name(), ".pem")) {
			continue
		}
		path := filepath.Join("/opt/etc/ssl/certs", entry.Name())
		if fi, e := os.Stat(path); e == nil && fi.Mode().IsRegular() && fi.Size() <= 128*1024 {
			if b, err := os.ReadFile(path); err == nil {
				roots.AppendCertsFromPEM(b)
			}
		}
	}
	return roots
}

func feedTLSConnection(ctx context.Context, network, addr string, cfg *tls.Config, lookup lookupHost, dial connectHost) (net.Conn, error) {
	ctx, cancelDial := context.WithTimeout(ctx, 22*time.Second)
	defer cancelDial()
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, feedConnect
	}
	ips, err := lookup(ctx, "ip", host)
	if err != nil {
		return nil, classifyFeedError(err, "dns")
	}
	var v4, v6 []netip.Addr
	for _, ip := range ips {
		if !publicFeedIP(ip) {
			continue
		}
		if ip.Unmap().Is4() {
			v4 = append(v4, ip.Unmap())
		} else {
			v6 = append(v6, ip)
		}
	}
	// Try both families even if the first TCP connection accepts and then
	// fails the TLS handshake. No subscription path is sent before validation.
	candidates := []netip.Addr{}
	for i := 0; i < len(v4) || i < len(v6); i++ {
		if i < len(v4) {
			candidates = append(candidates, v4[i])
		}
		if i < len(v6) {
			candidates = append(candidates, v6[i])
		}
	}
	problem := feedNotPublic
	for _, ip := range candidates {
		if ctx.Err() != nil {
			break
		}
		attempt, stop := context.WithTimeout(ctx, 4*time.Second)
		tcp, err := dial(attempt, network, net.JoinHostPort(ip.String(), port))
		stop()
		if err != nil {
			if !strings.HasPrefix(problem.code, "TLS") {
				problem = classifyFeedError(err, "tcp")
			}
			continue
		}
		opt := cfg.Clone()
		opt.ServerName = host
		conn := tls.Client(tcp, opt)
		step, cancel := context.WithTimeout(ctx, 7*time.Second)
		err = conn.HandshakeContext(step)
		cancel()
		if err == nil {
			return conn, nil
		}
		tcp.Close()
		problem = classifyFeedError(err, "tls")
	}
	return nil, problem
}

func feedOrigin(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = "443"
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

func feedCode(err error) string {
	if err == nil {
		return "OK"
	}
	var failure *feedFailure
	if errors.As(err, &failure) {
		return failure.code
	}
	return "RESPONSE"
}

func (p *panel) feedEvent(err error) {
	code := feedCode(err)
	if err != nil {
		p.add("warn", "Подписки", "Ошибка загрузки · "+code)
	}
	if p.trial && p.trialLog != nil {
		fmt.Fprintln(p.trialLog, "KF_FEED", code)
	}
}
