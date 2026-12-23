package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

var errTrial = errors.New("Пробный режим. Управление XKeen и обновление геобаз отключены")

// Only known read operations, network checks requested by the user and
// changes confined to the private session folder are available.
func trialAction(op string) bool {
	switch op {
	case "login", "logout", "status", "logs", "files", "geo", "diagnose", "xrayConnectionStatus",
		"read", "validate", "save", "backups", "snapshot", "preview", "restore",
		"profileGet", "profileSave", "feedList", "feedOpen", "feedFetch", "feedSave",
		"feedDelete", "feedPing", "logConfig", "logControl", "updateCheck", "updateStatus", "updateBackups", "dnsDiagnostics", "mihomoLive":
		return true
	}
	return false
}

func (p *panel) copyTrialConfigs() (int, error) {
	if !p.trial || p.data == "" {
		return 0, errTrial
	}
	source := &panel{base: p.base}
	count, total := 0, 0
	for core, names := range source.files() {
		if err := os.MkdirAll(p.dir(core), 0700); err != nil {
			return count, err
		}
		for _, name := range names {
			if core == "mihomo" && name != "config.yaml" {
				continue
			}
			path, err := source.filePath(core, name)
			if err != nil {
				return count, fmt.Errorf("Не удалось найти %s: %w", name, err)
			}
			raw, err := readFile(path)
			if err != nil {
				return count, fmt.Errorf("Не удалось скопировать %s: %w", name, err)
			}
			total += len(raw)
			if total > 8<<20 || count >= 128 {
				return count, errors.New("Для пробного запуска допускается до 128 файлов общим размером до 8 МиБ")
			}
			if err = atomic(filepath.Join(p.dir(core), name), raw, 0600); err != nil {
				return count, err
			}
			count++
		}
	}
	if count == 0 {
		return 0, errors.New("Нет обычных файлов /opt/etc/xray/configs/*.json или /opt/etc/mihomo/config.yaml. Рабочие настройки не менялись")
	}
	return count, nil
}

// Bind before making private copies. The only folder removed is the new,
// randomly named directory that this call creates in the extracted package.
func (p *panel) serveTrial(root string, ip net.IP, port string, duration time.Duration, out io.Writer) error {
	if p.demo || (!ip.IsLoopback() && !ip.IsPrivate()) {
		return errTrial
	}
	address := net.JoinHostPort(ip.String(), port)
	ln, err := net.Listen("tcp4", address)
	if err != nil {
		return fmt.Errorf("Не удалось занять %s. Проверьте адрес роутера или укажите другой порт: %w", address, err)
	}
	defer ln.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGHUP, syscall.SIGTERM)
	defer cancel()
	ctx, stop := context.WithTimeout(ctx, duration)
	defer stop()
	work, err := os.MkdirTemp(root, ".keenflow-try-")
	if err != nil {
		return err
	}
	defer func() {
		if err := os.RemoveAll(work); err != nil {
			fmt.Fprintln(os.Stderr, "Проверьте временные файлы в", work, err)
		}
	}()
	p.trial = true
	p.trialLog = out
	p.data = work
	count, err := p.copyTrialConfigs()
	if err != nil {
		return err
	}
	password := random(18)
	p.password = sum([]byte(password))
	p.identify()
	p.add("info", "KeenFlow", "Пробный режим. Работаем с временными копиями")
	srv := newServer(address)
	scheme := "http"
	if !ip.IsLoopback() {
		cert, e := certificate(work, ip)
		if e != nil {
			return e
		}
		scheme = "https"
		fmt.Fprintln(out, "SHA-256 временного сертификата:", sum(cert.Certificate[0]))
		srv.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	}
	srv.Handler = p.handler(scheme, ip.String(), port)
	fmt.Fprintf(out, "KeenFlow · пробный режим · скопировано файлов: %d\n%s://%s/\n", count, scheme, address)
	fmt.Fprintln(out, "Пароль на этот запуск:", password)
	fmt.Fprintln(out, "Панель остановится через час или по Ctrl+C. Изменения в копиях будут удалены.")
	go p.monitor(ctx.Done())
	done := make(chan error, 1)
	go func() {
		if srv.TLSConfig != nil {
			done <- srv.ServeTLS(ln, "", "")
		} else {
			done <- srv.Serve(ln)
		}
	}()
	select {
	case e := <-done:
		return e
	case <-ctx.Done():
		// Let any in-flight save finish before deleting the private copies.
		if err := srv.Shutdown(context.Background()); err != nil {
			return err
		}
		if e := <-done; !errors.Is(e, http.ErrServerClosed) {
			return e
		}
		fmt.Fprintln(out, "Пробный режим завершён. Настройки XKeen не менялись.")
		return nil
	}
}
