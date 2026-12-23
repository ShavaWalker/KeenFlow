package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

//go:embed web
var site embed.FS

type panel struct {
	trialLog                  io.Writer
	base, data, iface, listen string
	demo, trial               bool
	ops                       sync.Mutex
	feedMu                    sync.Mutex
	checks                    feedChecks
	switches                  coreSwitch
	mu                        sync.Mutex
	samples                   []sample
	events                    []event
	sessions                  map[string]time.Time
	lastAttempt               time.Time
	password                  string
	cores                     map[string]string
	updates                   updateCache
	updateSeen                string
	demoCore, selected        string
	device                    string
}
type request struct {
	URL, Name                                                             string
	Usage                                                                 feedUsage
	Endpoints                                                             []feedEndpoint
	Ticket                                                                string
	Password, NewPassword, Action, Core, File, Text, Revision, ID, Source string
	Level                                                                 string
	Pair                                                                  *linkedFile
}
type obj = map[string]any

func random(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	showVersion := flag.Bool("version", false, "Версия KeenFlow")
	updateHelper := flag.String("update-helper", "", "Внутренний помощник обновления")
	recoverUpdate := flag.Bool("recover-update", false, "Восстановить прерванное обновление")
	demo := flag.Bool("demo", runtime.GOOS == "windows", "Изолированный пример")
	trial := flag.Bool("try", false, "Временная панель на копиях конфигураций без управления XKeen")
	checkListen := flag.Bool("check-listen", false, "Проверить свободный адрес перед установкой")
	preview := flag.Duration("preview", 0, "Ограничить время локального показа демоверсии")
	addr := flag.String("listen", "127.0.0.1:8787", "IPv4:порт")
	data := flag.String("data", "", "Каталог данных панели")
	iface := flag.String("iface", "", "Сетевой интерфейс для графика")
	initPass := flag.Bool("init", false, "Создать пароль при установке")
	reset := flag.Bool("new-password", false, "Создать новый пароль при остановленной панели")
	flag.Parse()
	if *showVersion {
		fmt.Println("KeenFlow", panelVersion)
		return
	}
	if *updateHelper != "" {
		if err := runUpdateHelper(*updateHelper, *recoverUpdate); err != nil {
			os.Exit(1)
		}
		return
	}
	host, port, err := net.SplitHostPort(*addr)
	must(err)
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() == nil || (!ip.IsLoopback() && (!ip.IsPrivate() || *demo)) {
		log.Fatal("Нужен локальный IPv4. Демоверсия работает только через 127.0.0.1")
	}
	if *checkListen {
		ln, e := net.Listen("tcp4", *addr)
		if e != nil {
			log.Fatalf("Адрес %s недоступен. Проверьте адрес роутера или выберите свободный порт. %v", *addr, e)
		}
		must(ln.Close())
		return
	}
	if *data == "" {
		*data = "/opt/var/lib/keenflow"
		if *demo {
			*data = "keenflow-demo"
		}
	}
	p := &panel{base: "/opt", data: *data, iface: *iface, listen: *addr, demo: *demo, sessions: map[string]time.Time{}, cores: map[string]string{}, selected: "xray"}
	if *trial {
		if *demo || *initPass || *reset {
			log.Fatal("Пробный запуск несовместим с деморежимом и установкой")
		}
		root, e := os.Getwd()
		must(e)
		must(p.serveTrial(root, ip, port, time.Hour, os.Stdout))
		return
	}
	must(os.MkdirAll(*data, 0700))
	if *demo {
		if *preview > 0 {
			time.AfterFunc(*preview, func() { os.Exit(0) })
		}
		p.base = filepath.Join(*data, "sample")
		must(p.seed())
	} else {
		path := filepath.Join(*data, "access.sha256")
		b, e := os.ReadFile(path)
		if *reset || (*initPass && os.IsNotExist(e)) {
			pwd := random(18)
			must(atomic(path, []byte(sum([]byte(pwd))), 0600))
			fmt.Println("Пароль администратора KeenFlow (сохраните его):", pwd)
			return
		}
		must(e)
		if len(b) != 64 {
			log.Fatal("Ошибка файла авторизации")
		}
		if *initPass {
			fmt.Println("Сохранён прежний пароль")
			return
		}
		p.password = string(b)
	}
	p.identify()
	p.add("info", "KeenFlow", "Панель запущена")
	go p.monitor(nil)
	scheme := "http"
	srv := newServer(*addr)
	if !ip.IsLoopback() {
		scheme = "https"
		cert, e := certificate(p.data, ip)
		must(e)
		fmt.Println("SHA-256 сертификата:", sum(cert.Certificate[0]))
		srv.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	}
	srv.Handler = p.handler(scheme, host, port)
	listener, e := net.Listen("tcp", *addr)
	must(e)
	p.resumeSwitch()
	go p.watchUpdates()
	fmt.Printf("KeenFlow  •  %s://%s/\n", scheme, *addr)
	if scheme == "https" {
		log.Fatal(srv.ServeTLS(listener, "", ""))
	}
	if *demo && runtime.GOOS == "windows" && len(os.Args) == 1 {
		openDemo()
	}
	log.Fatal(srv.Serve(listener))
}

func newServer(addr string) *http.Server {
	return &http.Server{Addr: addr, ReadHeaderTimeout: 6 * time.Second, ReadTimeout: 25 * time.Second, IdleTimeout: 30 * time.Second, WriteTimeout: 90 * time.Second, MaxHeaderBytes: 16384}
}

func certificate(dir string, ip net.IP) (tls.Certificate, error) {
	cf, kf := filepath.Join(dir, "local.crt"), filepath.Join(dir, "local.key")
	if c, e := tls.LoadX509KeyPair(cf, kf); e == nil {
		if leaf, e := x509.ParseCertificate(c.Certificate[0]); e == nil && leaf.VerifyHostname(ip.String()) == nil && leaf.NotAfter.After(time.Now()) {
			return c, nil
		}
	}
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		return tls.Certificate{}, e
	}
	now := time.Now()
	tmpl := &x509.Certificate{SerialNumber: new(big.Int).SetBytes([]byte(random(12))), Subject: pkix.Name{CommonName: "KeenFlow"}, IPAddresses: []net.IP{ip}, NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(1, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, e := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if e != nil {
		return tls.Certificate{}, e
	}
	kb, e := x509.MarshalECPrivateKey(key)
	if e != nil {
		return tls.Certificate{}, e
	}
	if e = atomic(kf, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0600); e != nil {
		return tls.Certificate{}, e
	}
	if e = atomic(cf, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); e != nil {
		return tls.Certificate{}, e
	}
	return tls.LoadX509KeyPair(cf, kf)
}
func (p *panel) handler(scheme, host, port string) http.Handler {
	sub, _ := fs.Sub(site, "web")
	files := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; object-src 'none'; form-action 'self'")
		h.Set("Cache-Control", "no-store")
		if r.Host != net.JoinHostPort(host, port) && !(host == "127.0.0.1" && r.Host == "localhost:"+port) {
			http.Error(w, "Host", 403)
			return
		}
		if r.URL.Path == "/healthz" && r.Method == http.MethodGet {
			h.Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(obj{"version": panelVersion})
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			if r.URL.Path == "/vendor/" {
				http.NotFound(w, r)
				return
			}
			files.ServeHTTP(w, r)
			return
		}
		if r.Method != "POST" || r.Header.Get("X-KeenFlow") != "1" || r.Header.Get("Origin") != scheme+"://"+r.Host {
			http.Error(w, "Origin", 403)
			return
		}
		h.Set("Content-Type", "application/json; charset=utf-8")
		send := func(code int, v any) { w.WriteHeader(code); _ = json.NewEncoder(w).Encode(v) }
		var q request
		if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&q); e != nil {
			send(400, obj{"error": "Проверьте размер и формат запроса"})
			return
		}
		op := strings.TrimPrefix(r.URL.Path, "/api/")
		if !p.demo {
			if !p.authorize(w, r, op, q.Password) {
				send(401, obj{"error": "Требуется вход"})
				return
			}
		}
		if op == "applyXrayConnection" {
			// Allow the restart and its possible rollback to finish before responding.
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Minute))
		}
		v, e := p.api(op, q)
		if e != nil {
			send(400, obj{"error": e.Error()})
			return
		}
		if v == nil {
			v = obj{"ok": true}
		}
		send(200, v)
	})
}
func (p *panel) authorize(w http.ResponseWriter, r *http.Request, op, pwd string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	for k, end := range p.sessions {
		if end.Before(now) {
			delete(p.sessions, k)
		}
	}
	cookie := &http.Cookie{Name: "keenflow_admin", Path: "/api/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode}
	if p.trial {
		cookie.Name = "keenflow_trial"
	}
	if op == "login" {
		if now.Sub(p.lastAttempt) < time.Second {
			return false
		}
		p.lastAttempt = now
		if subtle.ConstantTimeCompare([]byte(sum([]byte(pwd))), []byte(p.password)) != 1 {
			return false
		}
		if len(p.sessions) >= 16 {
			p.sessions = map[string]time.Time{}
		}
		cookie.Value = random(32)
		p.sessions[cookie.Value] = now.Add(8 * time.Hour)
		http.SetCookie(w, cookie)
		return true
	}
	c, e := r.Cookie(cookie.Name)
	if e != nil {
		return false
	}
	if _, ok := p.sessions[c.Value]; !ok {
		return false
	}
	if op == "logout" {
		delete(p.sessions, c.Value)
		cookie.MaxAge = -1
		http.SetCookie(w, cookie)
	}
	return true
}

func (p *panel) api(op string, q request) (any, error) {
	if p.trial && !trialAction(op) {
		return nil, errTrial
	}
	if p.updateJobStatus().Busy {
		switch op {
		case "status", "logs", "files", "read", "preview", "backups", "updateCheck", "updateStatus", "updateBackups", "dnsDiagnostics", "mihomoLive", "login", "logout":
		default:
			return nil, errors.New("Дождитесь завершения обновления")
		}
	}
	switch op {
	case "switchDecision":
		return p.switchDecision(q)
	case "switchStatus":
		return p.switchStatus(), nil
	case "service":
		if coreName(q.Action) != "" {
			return p.beginSwitch(q)
		}
	case "feedPing":
		return p.checks.measure(q)
	case "feedFetch", "feedList", "feedOpen", "feedSave", "feedDelete":
		return p.feedAPI(op, q)
	case "login", "logout":
		return nil, nil
	case "changePassword":
		if p.demo || p.trial {
			return nil, errors.New("В деморежиме пароль не изменяется")
		}
		if len([]byte(q.NewPassword)) < 8 || len([]byte(q.NewPassword)) > 256 {
			return nil, errors.New("Новый пароль должен содержать от 8 до 256 символов")
		}
		if subtle.ConstantTimeCompare([]byte(sum([]byte(q.NewPassword))), []byte(p.password)) == 1 {
			return nil, errors.New("Новый пароль должен отличаться от текущего")
		}
		if err := atomic(filepath.Join(p.data, "access.sha256"), []byte(sum([]byte(q.NewPassword))), 0600); err != nil {
			return nil, fmt.Errorf("Не удалось сохранить пароль: %w", err)
		}
		p.password = sum([]byte(q.NewPassword))
		return obj{"message": "Пароль изменён"}, nil
	case "status":
		return p.status(q.Source), nil
	case "logs":
		return p.logs(q.Source)
	case "logConfig":
		return p.logConfig(q.Source)
	case "files":
		return p.files(), nil
	case "backups":
		return p.backups(), nil
	case "geo":
		return p.geoInfo(), nil
	case "updateCheck":
		return p.updateCheck()
	case "updateStatus":
		return p.updateJobStatus(), nil
	case "updateBackups":
		return p.updateBackups(), nil
	case "updateInstall":
		return p.startUpdate(q, false)
	case "updateRestore":
		return p.startUpdate(q, true)
	case "dnsDiagnostics":
		return p.dnsDiagnostics()
	case "mihomoLive":
		return p.mihomoLive()
	}
	if !p.ops.TryLock() {
		if p.switchStatus().Busy {
			if op == "read" || op == "preview" {
				return p.config(op, q)
			}
			return nil, errors.New("Сначала завершите переключение ядра. Изменения пока остаются в черновике")
		}
		return nil, errors.New("Дождитесь завершения текущей операции")
	}
	defer p.ops.Unlock()
	switch op {
	case "xrayConnectionStatus":
		return p.xrayConnectionStatus(), nil
	case "applyXrayConnection":
		return p.applyXrayConnection(q, func() error { _, err := p.service("restart", true); return err })
	case "applyXrayBundle":
		return p.applyXrayBundle(q, func() error { _, err := p.service("restart", true); return err })
	case "diagnose":
		return p.diagnose(), nil
	case "logControl":
		return p.logControl(q)
	case "service":
		return p.service(q.Action)
	case "geoUpdate", "profileSave", "profileGet":
		return p.xrayTools(op, q)
	case "read", "save", "validate", "restore", "snapshot", "preview":
		if q.Pair != nil && (op == "save" || op == "validate") {
			return p.savePair(op, q)
		}
		return p.config(op, q)
	}
	return nil, errors.New("Неизвестная операция")
}
