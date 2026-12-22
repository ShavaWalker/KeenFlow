package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

func (p *panel) mihomoController() (string, string, error) {
	path, err := p.filePath("mihomo", "config.yaml")
	if err != nil {
		return "", "", errors.New("Не найден config.yaml Mihomo")
	}
	b, err := readFile(path)
	if err != nil {
		return "", "", errors.New("Не найден config.yaml Mihomo")
	}
	var config map[string]any
	if err = yaml.Unmarshal(b, &config); err != nil {
		return "", "", errors.New("Не удалось прочитать config.yaml Mihomo")
	}
	raw := strings.TrimSpace(fmt.Sprint(config["external-controller"]))
	if raw == "" || raw == "<nil>" {
		return "", "", errors.New("В config.yaml не задан external-controller")
	}
	if strings.HasPrefix(raw, "unix:") {
		return "", "", errors.New("Unix-сокет Clash API пока не поддерживается")
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return "", "", errors.New("Некорректный адрес external-controller")
	}
	host := strings.Trim(u.Hostname(), "[]")
	if host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	if host != "localhost" && host != "127.0.0.1" && host != "::1" {
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			return "", "", errors.New("Для безопасности разрешён только локальный Clash API")
		}
	}
	u.Host = net.JoinHostPort(host, u.Port())
	if u.Port() == "" {
		u.Host = net.JoinHostPort(host, "80")
	}
	secret, _ := config["secret"].(string)
	return strings.TrimRight(u.String(), "/"), secret, nil
}

func mihomoGet(base, secret, path string) (map[string]any, error) {
	req, err := http.NewRequest(http.MethodGet, base+path, nil)
	if err != nil {
		return nil, err
	}
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	client := &http.Client{Timeout: 2500 * time.Millisecond}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("Clash API Mihomo недоступен. Проверьте, что ядро запущено")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, errors.New("Clash API Mihomo отклонил запрос. Проверьте secret")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Clash API Mihomo вернул HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if err = json.Unmarshal(b, &result); err != nil {
		return nil, errors.New("Clash API Mihomo вернул некорректный JSON")
	}
	return result, nil
}

func (p *panel) mihomoLive() (obj, error) {
	if p.demo {
		return obj{
			"available":       true,
			"endpoint":        "127.0.0.1:9090",
			"connections":     []obj{{"id": "demo-1", "metadata": obj{"sourceIP": "192.168.1.21", "host": "example.com", "destinationIP": "93.184.216.34", "destinationPort": "443", "network": "tcp"}, "chains": []any{"Proxy", "DIRECT"}, "rule": "MATCH", "upload": 1024, "download": 8192}},
			"proxyCount":      2,
			"connectionCount": 1,
		}, nil
	}
	base, secret, err := p.mihomoController()
	if err != nil {
		return obj{"available": false, "error": err.Error()}, nil
	}
	connections, err := mihomoGet(base, secret, "/connections")
	if err != nil {
		return obj{"available": false, "endpoint": strings.TrimPrefix(base, "http://"), "error": err.Error()}, nil
	}
	proxies, _ := mihomoGet(base, secret, "/proxies")
	list, _ := connections["connections"].([]any)
	proxyCount := 0
	if values, ok := proxies["proxies"].(map[string]any); ok {
		proxyCount = len(values)
	}
	return obj{
		"available":       true,
		"endpoint":        strings.TrimPrefix(base, "http://"),
		"connections":     list,
		"connectionCount": len(list),
		"proxyCount":      proxyCount,
	}, nil
}
