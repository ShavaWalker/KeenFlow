package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Build a standalone profile without transparent listeners, TUN, DNS listeners,
// external UI or rule providers. Never run the user's full profile alongside XKeen.
func probeNodes(raw []byte, dir string) ([]map[string]any, error) {
	var conf map[string]any
	if yaml.Unmarshal(raw, &conf) != nil {
		return nil, errors.New("Не удалось прочитать конфигурацию Mihomo")
	}
	var nodes []map[string]any
	add := func(items any, override map[string]any) error {
		list, ok := items.([]any)
		if !ok || len(list) == 0 {
			return errors.New("В источнике Mihomo нет серверов")
		}
		for _, item := range list {
			m, ok := item.(map[string]any)
			if !ok || m["type"] == nil || m["server"] == nil || m["port"] == nil || (m["dialer-proxy"] != nil && m["dialer-proxy"] != "") {
				return errors.New("Сервер Mihomo требует дополнительной цепочки или не поддерживается проверкой")
			}
			switch m["type"] {
			case "vless", "vmess", "trojan", "ss", "ssr", "socks5", "http", "hysteria", "hysteria2", "tuic", "anytls", "snell", "mieru", "ssh":
			default:
				return errors.New("Тип сервера Mihomo не поддерживается изолированной проверкой")
			}
			copyNode := map[string]any{}
			for k, v := range m {
				copyNode[k] = v
			}
			for k, v := range override {
				switch k {
				case "udp", "tfo", "mptcp", "skip-cert-verify":
					copyNode[k] = v
				default:
					return errors.New("Параметры override провайдера не поддерживаются проверкой")
				}
			}
			copyNode["name"] = fmt.Sprintf("kf-node-%d", len(nodes)+1)
			nodes = append(nodes, copyNode)
			if len(nodes) > 16 {
				return errors.New("Для безопасной проверки оставьте не больше 16 серверов Mihomo")
			}
		}
		return nil
	}
	if list, ok := conf["proxies"].([]any); ok && len(list) > 0 {
		if err := add(conf["proxies"], nil); err != nil {
			return nil, err
		}
	}
	providers, _ := conf["proxy-providers"].(map[string]any)
	keys := make([]string, 0, len(providers))
	for k := range providers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		p, ok := providers[key].(map[string]any)
		if !ok || p["filter"] != nil || p["exclude-filter"] != nil || p["exclude-type"] != nil {
			return nil, errors.New("Фильтры провайдера Mihomo не поддерживаются проверкой")
		}
		override, _ := p["override"].(map[string]any)
		var items any
		switch p["type"] {
		case "inline":
			items = p["payload"]
		case "file", "http":
			path, _ := p["path"].(string)
			if path == "" {
				return nil, errors.New("Нет локального файла провайдера Mihomo")
			}
			if !filepath.IsAbs(path) {
				path = filepath.Join(dir, path)
			}
			root, e1 := filepath.EvalSymlinks(dir)
			file, e2 := filepath.EvalSymlinks(path)
			rel, e3 := filepath.Rel(root, file)
			if e1 != nil || e2 != nil || e3 != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
				return nil, errors.New("Локальный файл провайдера отсутствует или находится вне каталога Mihomo")
			}
			b, err := readFile(file)
			var cached map[string]any
			if err != nil || yaml.Unmarshal(b, &cached) != nil {
				return nil, errors.New("Не удалось прочитать локальный файл провайдера Mihomo")
			}
			items = cached["proxies"]
		default:
			return nil, errors.New("Тип провайдера Mihomo не поддерживается проверкой")
		}
		if err := add(items, override); err != nil {
			return nil, err
		}
	}
	if len(nodes) == 0 {
		return nil, errors.New("Нет серверов Mihomo для проверки")
	}
	return nodes, nil
}

func probeProfile(nodes []map[string]any, port, controller int, secret string) ([]byte, error) {
	names := make([]string, len(nodes))
	for i := range nodes {
		names[i] = fmt.Sprintf("kf-node-%d", i+1)
	}
	return yaml.Marshal(map[string]any{
		"port": port, "bind-address": "127.0.0.1", "allow-lan": false,
		"external-controller": fmt.Sprintf("127.0.0.1:%d", controller), "secret": secret,
		"mode": "rule", "log-level": "silent", "proxies": nodes,
		"proxy-groups": []any{map[string]any{"name": "KF-PROBE", "type": "select", "proxies": names}},
		"rules":        []string{"MATCH,KF-PROBE"},
	})
}

// The HTTPS request must traverse the supplied proxy and return the expected
// status. Redirects and ordinary direct connections cannot pass this check.
func proxyHTTPSReady(proxyURL string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 11*time.Second)
	defer cancel()
	return proxyHTTPSReadyContext(ctx, proxyURL)
}

func proxyHTTPSReadyContext(ctx context.Context, proxyURL string) bool {
	proxy, err := url.Parse(proxyURL)
	if err != nil {
		return false
	}
	transport := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, endpoint := range []string{"https://cp.cloudflare.com/generate_204", "https://www.google.com/generate_204"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return false
		}
		r, err := client.Do(req)
		if err == nil {
			r.Body.Close()
			if r.StatusCode == http.StatusNoContent {
				return true
			}
		}
	}
	return false
}

func loopbackListener() (net.Listener, int, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, 0, err
	}
	return l, l.Addr().(*net.TCPAddr).Port, nil
}

func (p *panel) probeMihomo() error {
	if p.demo || p.trial {
		return nil
	}
	path, err := p.filePath("mihomo", "config.yaml")
	if err != nil {
		return errors.New("Не удалось открыть конфигурацию Mihomo")
	}
	raw, err := readFile(path)
	if err != nil {
		return err
	}
	return p.probeMihomoProfile(raw, p.dir("mihomo"))
}

func (p *panel) probeMihomoProfile(raw []byte, dir string) error {
	nodes, err := probeNodes(raw, dir)
	if err != nil {
		return err
	}
	// The separate executable name keeps the probe invisible to XKeen's pidof.
	parent := filepath.Join(p.base, "var/lib")
	if err = secureProbeParent(p.base); err != nil {
		return errors.New("Каталог /opt/var/lib недоступен для безопасной проверки Mihomo")
	}
	tmp, err := os.MkdirTemp(parent, ".keenflow-probe-")
	if err != nil {
		return errors.New("Не удалось создать временный каталог проверки Mihomo")
	}
	defer os.RemoveAll(tmp)
	binary := filepath.Join(tmp, "kf-mh-probe")
	if err = os.Link(p.program("mihomo"), binary); err != nil {
		return errors.New("Не удалось создать временную ссылку на Mihomo")
	}
	proxyListener, port, err := loopbackListener()
	if err != nil {
		return errors.New("Нет свободного локального порта проверки")
	}
	defer proxyListener.Close()
	controlListener, controller, err := loopbackListener()
	if err != nil {
		return errors.New("Нет свободного порта управления проверкой")
	}
	defer controlListener.Close()
	secret := random(24)
	profile, err := probeProfile(nodes, port, controller, secret)
	if err != nil {
		return err
	}
	cfg := filepath.Join(tmp, "config.yaml")
	if err = os.WriteFile(cfg, profile, 0640); err != nil {
		return errors.New("Не удалось записать временную конфигурацию проверки")
	}
	if err = prepareProbeFile(p.base, cfg); err != nil {
		return errors.New("Не удалось установить права временной конфигурации")
	}
	if err = prepareProbeDir(p.base, tmp); err != nil {
		return errors.New("Не удалось подготовить доступ пользователя xkeen к проверке Mihomo")
	}
	cmd := exec.Command(binary, "-d", tmp, "-f", cfg)
	cmd.Env = append(os.Environ(), "HOME="+tmp)
	if err = prepareProbeProcess(p.base, cmd); err != nil {
		return err
	}
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer null.Close()
	cmd.Stdout, cmd.Stderr = null, null
	proxyListener.Close()
	controlListener.Close()
	if err = cmd.Start(); err != nil {
		return errors.New("Не удалось запустить изолированный Mihomo")
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	defer stopProbeProcess(cmd, exited)
	transport := &http.Transport{Proxy: nil}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", controller)
	control := func(method, route string, body []byte) bool {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, method, baseURL+route, bytes.NewReader(body))
		if err != nil {
			return false
		}
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode >= 200 && resp.StatusCode < 300
	}
	started := false
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
		if control(http.MethodGet, "/version", nil) {
			started = true
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if !started {
		return errors.New("Изолированный Mihomo не запустился. Рабочее ядро не изменено")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	for i := range nodes {
		if ctx.Err() != nil {
			return errors.New("Время проверки Mihomo истекло. Рабочее ядро не изменено")
		}
		body, _ := json.Marshal(map[string]string{"name": fmt.Sprintf("kf-node-%d", i+1)})
		if !control(http.MethodPut, "/proxies/KF-PROBE", body) || !proxyHTTPSReadyContext(ctx, fmt.Sprintf("http://127.0.0.1:%d", port)) {
			return fmt.Errorf("Сервер Mihomo №%d из %d не подтвердил HTTPS. Переключение отменено, рабочее ядро не изменено", i+1, len(nodes))
		}
	}
	return nil
}
