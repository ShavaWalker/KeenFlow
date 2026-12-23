package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/tidwall/jsonc"
)

type updateChange struct{ Name, Before, After string }

// Locate one JSON value without changing comments or formatting elsewhere.
func jsonField(raw []byte, field string) (int, int, bool) {
	d := json.NewDecoder(bytes.NewReader(raw))
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return 0, 0, false
	}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return 0, 0, false
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return 0, 0, false
		}
		if key == field {
			end := int(d.InputOffset())
			return end - len(value), end, true
		}
	}
	return 0, 0, false
}
func flattenXraySettings(protocol string, raw []byte) ([]byte, bool, error) {
	var settings map[string]json.RawMessage
	if json.Unmarshal(raw, &settings) != nil {
		return nil, false, errors.New("Некорректные settings")
	}
	key := "servers"
	if protocol == "vless" || protocol == "vmess" {
		key = "vnext"
	}
	nested, exists := settings[key]
	if !exists {
		return nil, false, nil
	}
	allowedFields := map[string]string{
		"vless":       "address port level email id flow seed encryption multiplex reverse testpre testseed",
		"vmess":       "address port level email id security experiments multiplex",
		"trojan":      "address port level email password",
		"shadowsocks": "address port level email method password",
		"socks":       "address port level email user pass",
		"http":        "address port level email user pass headers",
	}[protocol]
	if allowedFields == "" {
		return nil, false, errors.New("Неподдерживаемый протокол")
	}
	var endpoints []map[string]json.RawMessage
	if json.Unmarshal(nested, &endpoints) != nil || len(endpoints) != 1 {
		return nil, false, errors.New("Нужен один сервер в каждом outbound")
	}
	endpoint := endpoints[0]
	if users, ok := endpoint["users"]; ok {
		var list []map[string]json.RawMessage
		if json.Unmarshal(users, &list) != nil || len(list) != 1 {
			return nil, false, errors.New("Нужен один пользователь в каждом outbound")
		}
		delete(endpoint, "users")
		for k, v := range list[0] {
			if protocol == "vmess" && k == "alterId" {
				var n int
				if json.Unmarshal(v, &n) != nil || n != 0 {
					return nil, false, errors.New("VMess alterId требует ручной проверки")
				}
				continue
			}
			if _, duplicate := endpoint[k]; duplicate {
				return nil, false, errors.New("Повторяющийся параметр пользователя")
			}
			endpoint[k] = v
		}
	}
	delete(settings, key)
	allowedSet := " " + allowedFields + " "
	for _, fields := range []map[string]json.RawMessage{settings, endpoint} {
		for k := range fields {
			if !strings.Contains(allowedSet, " "+k+" ") {
				return nil, false, fmt.Errorf("Параметр %s требует ручной проверки", k)
			}
		}
	}
	for k, v := range endpoint {
		if old, exists := settings[k]; exists && !reflect.DeepEqual(old, v) {
			return nil, false, errors.New("Конфликт параметров outbound")
		}
		settings[k] = v
	}
	b, err := json.MarshalIndent(settings, "", "  ")
	return b, true, err
}
func migrateXrayJSON(original []byte) ([]byte, bool, error) {
	clean := jsonc.ToJSON(original)
	if !json.Valid(clean) {
		return nil, false, errors.New("Некорректный JSON Xray")
	}
	start, end, ok := jsonField(clean, "outbounds")
	if !ok {
		return original, false, nil
	}
	array := clean[start:end]
	d := json.NewDecoder(bytes.NewReader(array))
	t, err := d.Token()
	if err != nil || t != json.Delim('[') {
		return nil, false, nil
	}
	type edit struct {
		start, end int
		text       []byte
	}
	edits := []edit{}
	for d.More() {
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil {
			return nil, false, err
		}
		offset := start + int(d.InputOffset()) - len(raw)
		var node struct {
			Protocol string `json:"protocol"`
		}
		if json.Unmarshal(raw, &node) != nil {
			continue
		}
		switch node.Protocol {
		case "vless", "vmess", "trojan", "shadowsocks", "socks", "http":
		default:
			continue
		}
		a, b, ok := jsonField(raw, "settings")
		if !ok {
			continue
		}
		flat, changed, err := flattenXraySettings(node.Protocol, raw[a:b])
		if err != nil {
			return nil, false, err
		}
		if !changed {
			continue
		}
		a += offset
		b += offset
		if !bytes.Equal(original[a:b], clean[a:b]) {
			return nil, false, errors.New("Комментарии или завершающие запятые внутри settings требуют ручной миграции")
		}
		line := bytes.LastIndexByte(original[:a], '\n') + 1
		indent := original[line:a]
		n := 0
		for n < len(indent) && (indent[n] == ' ' || indent[n] == '\t') {
			n++
		}
		flat = bytes.ReplaceAll(flat, []byte("\n"), append([]byte("\n"), indent[:n]...))
		edits = append(edits, edit{a, b, flat})
	}
	if len(edits) == 0 {
		return original, false, nil
	}
	out := append([]byte(nil), original...)
	for i := len(edits) - 1; i >= 0; i-- {
		e := edits[i]
		next := make([]byte, 0, len(out)+len(e.text)-(e.end-e.start))
		next = append(next, out[:e.start]...)
		next = append(next, e.text...)
		next = append(next, out[e.end:]...)
		out = next
	}
	return out, true, nil
}
func (p *panel) xrayMigrationInfo() (bool, string) {
	found := false
	for _, name := range p.files()["xray"] {
		path, err := p.filePath("xray", name)
		if err != nil {
			return false, "Не удалось прочитать конфигурацию Xray"
		}
		b, err := readFile(path)
		if err != nil {
			return false, "Не удалось прочитать конфигурацию Xray"
		}
		_, changed, err := migrateXrayJSON(b)
		if err != nil {
			return false, "Автоматическая миграция недоступна. " + err.Error()
		}
		found = found || changed
	}
	if found {
		return true, "Для новых версий Xray может потребоваться преобразование исходящих подключений"
	}
	return false, ""
}
func (p *panel) stageXrayMigration(root string) ([]updateChange, string, error) {
	dst := filepath.Join(root, "config")
	budget, count := int64(32<<20), 0
	if err := snapshotTree(p.dir("xray"), dst, &budget, &count); err != nil {
		return nil, "", err
	}
	changes := []updateChange{}
	for _, name := range p.files()["xray"] {
		path := filepath.Join(dst, name)
		b, err := readFile(path)
		if err != nil {
			return nil, "", err
		}
		next, changed, err := migrateXrayJSON(b)
		if err != nil {
			return nil, "", err
		}
		if !changed {
			continue
		}
		if err = os.WriteFile(path, next, 0600); err != nil {
			return nil, "", err
		}
		changes = append(changes, updateChange{Name: name, Before: sum(b), After: sum(next)})
	}
	return changes, dst, nil
}
