package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tidwall/jsonc"
	"go.yaml.in/yaml/v3"
)

const maxFile = 2 << 20

var safeName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$")

func atomic(path string, b []byte, mode os.FileMode) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".keenflow-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, e = f.Write(b); e != nil {
		return e
	}
	if e = keepOwner(f, path); e != nil {
		return e
	}
	if e = f.Chmod(mode.Perm()); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}
func (p *panel) dir(core string) string {
	if p.trial {
		return filepath.Join(p.data, "copies", core)
	}
	if core == "mihomo" {
		return filepath.Join(p.base, "etc/mihomo")
	}
	return filepath.Join(p.base, "etc/xray/configs")
}
// filePath resolves a managed configuration file while keeping symlinks inside
// the core directory. XKeen commonly exposes Mihomo's active profile through
// /opt/etc/mihomo/config.yaml -> profiles/default.yaml.
func (p *panel) filePath(core, name string) (string, error) {
	if !allowed(core, name) {
		return "", errors.New("Файл недоступен")
	}
	dir := p.dir(core)
	path := filepath.Join(dir, name)
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(realDir, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", errors.New("Ссылка на файл выходит за каталог конфигурации")
	}
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("Файл отсутствует или не является обычным файлом")
	}
	return target, nil
}
func allowed(core, name string) bool {
	if !safeName.MatchString(name) {
		return false
	}
	ext := filepath.Ext(name)
	return (core == "xray" && ext == ".json") || (core == "mihomo" && (ext == ".yaml" || ext == ".yml"))
}
func (p *panel) files() map[string][]string {
	m := map[string][]string{"xray": {}, "mihomo": {}}
	for core := range m {
		entries, _ := os.ReadDir(p.dir(core))
		for _, f := range entries {
			if !allowed(core, f.Name()) {
				continue
			}
			if _, err := p.filePath(core, f.Name()); err == nil {
				m[core] = append(m[core], f.Name())
			}
		}
		sort.Strings(m[core])
	}
	return m
}
func readFile(path string) ([]byte, error) {
	fi, e := os.Lstat(path)
	if e != nil || !fi.Mode().IsRegular() {
		return nil, errors.New("Файл отсутствует или является ссылкой")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, maxFile+1))
	if e != nil {
		return nil, e
	}
	if len(b) > maxFile {
		return nil, errors.New("Файл больше 2 МиБ")
	}
	if !utf8.Valid(b) {
		return nil, errors.New("Нужна кодировка UTF-8")
	}
	return b, nil
}
func syntax(core string, b []byte) error {
	if len(b) > maxFile {
		return errors.New("Файл больше 2 МиБ")
	}
	var config map[string]any
	if core == "xray" {
		clean := jsonc.ToJSON(b)
		if e := json.Unmarshal(clean, &config); e != nil {
			if s, ok := e.(*json.SyntaxError); ok {
				return fmt.Errorf("JSON, строка %d: %s", 1+bytes.Count(clean[:s.Offset], []byte("\n")), e)
			}
			return e
		}
		for _, k := range []string{"inbounds", "outbounds"} {
			if v, ok := config[k]; ok {
				if _, ok := v.([]any); !ok {
					return fmt.Errorf("%s должен быть массивом", k)
				}
			}
		}
		if v, ok := config["routing"]; ok {
			if _, ok := v.(map[string]any); !ok {
				return errors.New("routing должен быть объектом")
			}
		}
	} else {
		d := yaml.NewDecoder(bytes.NewReader(b))
		if e := d.Decode(&config); e != nil {
			return fmt.Errorf("Ошибка YAML: %s", e)
		}
		if d.Decode(new(any)) != io.EOF {
			return errors.New("Нужен один YAML-документ")
		}
		for _, k := range []string{"proxies", "proxy-groups", "rules"} {
			if v, ok := config[k]; ok {
				if _, ok := v.([]any); !ok {
					return fmt.Errorf("%s должен быть списком", k)
				}
			}
		}
	}
	if config == nil {
		return errors.New("Ожидается объект конфигурации")
	}
	return nil
}

// Test a staged copy, so even a failed native check leaves the original intact.
func (p *panel) testCore(core, file string, candidate []byte, extra ...*linkedFile) error {
	dir := p.dir(core)
	if core == "xray" {
		if file != "" {
			tmp, e := os.MkdirTemp(p.data, "check-")
			if e != nil {
				return e
			}
			defer os.RemoveAll(tmp)
			entries, e := os.ReadDir(dir)
			if e != nil {
				return e
			}
			for _, f := range entries {
				if !strings.HasSuffix(f.Name(), ".json") {
					continue
				}
				data := candidate
				if len(extra) > 0 && f.Name() == extra[0].File {
					data = []byte(extra[0].Text)
				} else if f.Name() != file {
					data, e = readFile(filepath.Join(dir, f.Name()))
					if e != nil {
						return fmt.Errorf("%s: %w", f.Name(), e)
					}
				}
				if e = os.WriteFile(filepath.Join(tmp, f.Name()), data, 0600); e != nil {
					return e
				}
			}
			dir = tmp
		}
		_, e := p.run(30, "xray", "run", "-test", "-confdir", dir)
		return e
	}
	path := filepath.Join(dir, "config.yaml")
	if file != "" {
		tmp, e := os.MkdirTemp(p.data, "check-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(tmp)
		path = filepath.Join(tmp, "config.yaml")
		if e = os.WriteFile(path, candidate, 0600); e != nil {
			return e
		}
	}
	_, e := p.run(30, "mihomo", "-t", "-d", dir, "-f", path)
	return e
}

type backup struct {
	ID, Core, File string
	T, Size        int64
}

func (p *panel) backupPath(core, name, id string) string {
	return filepath.Join(p.data, "backups", core, name, id)
}

var backupID = regexp.MustCompile("^[0-9]{19}-[A-Za-z0-9_-]{8}$")

func (p *panel) backups() []backup {
	result := []backup{}
	for _, core := range []string{"xray", "mihomo"} {
		names, _ := os.ReadDir(p.backupPath(core, "", ""))
		for _, name := range names {
			if !name.IsDir() || !allowed(core, name.Name()) {
				continue
			}
			entries, _ := os.ReadDir(p.backupPath(core, name.Name(), ""))
			for _, f := range entries {
				if !backupID.MatchString(f.Name()) || !f.Type().IsRegular() {
					continue
				}
				if fi, e := f.Info(); e == nil {
					result = append(result, backup{f.Name(), core, name.Name(), fi.ModTime().Unix(), fi.Size()})
				}
			}
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID > result[j].ID })
	return result
}
func (p *panel) backup(core, file string, b []byte) error {
	id := fmt.Sprintf("%019d-%s", time.Now().UnixNano(), random(6))
	path := p.backupPath(core, file, id)
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	if e := atomic(path, b, 0600); e != nil {
		return e
	}
	count := 0
	for _, item := range p.backups() {
		if item.Core == core && item.File == file {
			count++
			if count > 15 && item.ID != id {
				_ = os.Remove(p.backupPath(core, file, item.ID))
			}
		}
	}
	return nil
}
func (p *panel) config(op string, q request) (any, error) {
	if !allowed(q.Core, q.File) {
		return nil, errors.New("Файл недоступен")
	}
	path, e := p.filePath(q.Core, q.File)
	if e != nil {
		return nil, e
	}
	candidate := []byte(q.Text)
	if op == "preview" || op == "restore" {
		if !backupID.MatchString(q.ID) {
			return nil, errors.New("Неверная копия")
		}
		var e error
		candidate, e = readFile(p.backupPath(q.Core, q.File, q.ID))
		if e != nil {
			return nil, e
		}
		if op == "preview" {
			return obj{"text": string(candidate)}, nil
		}
	}
	old, e := readFile(path)
	if e != nil {
		return nil, e
	}
	rev := sum(old)
	if op == "read" {
		return obj{"text": string(old), "revision": rev}, nil
	}
	if op == "snapshot" {
		if e = p.backup(q.Core, q.File, old); e != nil {
			return nil, e
		}
		p.add("success", "KeenFlow", "Создана копия "+q.File)
		return nil, nil
	}
	if op != "validate" && q.Revision != rev {
		return nil, errors.New("Файл изменён в другой вкладке или на роутере. Скачайте черновик и откройте файл заново")
	}
	if e = syntax(q.Core, candidate); e != nil {
		return nil, e
	}
	if !p.demo {
		if q.Core == "mihomo" && q.File != "config.yaml" {
			return nil, errors.New("Дополнительные YAML-файлы доступны только для просмотра")
		}
		if !p.trial {
			if e = p.testCore(q.Core, q.File, candidate); e != nil {
				return nil, e
			}
		}
	}
	if op == "validate" {
		p.add("success", "KeenFlow", "Проверен файл "+q.File)
		return nil, nil
	}
	if bytes.Equal(old, candidate) {
		return obj{"revision": rev, "unchanged": true}, nil
	}
	if e = p.backup(q.Core, q.File, old); e != nil {
		return nil, fmt.Errorf("Не удалось создать копию: %w", e)
	}
	now, e := readFile(path)
	if e != nil || !bytes.Equal(old, now) {
		return nil, errors.New("Файл был изменён во время проверки")
	}
	fi, e := os.Stat(path)
	if e != nil {
		return nil, e
	}
	if e = atomic(path, candidate, fi.Mode().Perm()); e != nil {
		return nil, e
	}
	msg := "Сохранён файл "
	if op == "restore" {
		msg = "Восстановлен файл "
	}
	p.add("success", "KeenFlow", msg+q.File)
	return obj{"revision": sum(candidate)}, nil
}

func (p *panel) seed() error {
	for _, core := range []string{"xray", "mihomo"} {
		if e := os.MkdirAll(p.dir(core), 0700); e != nil {
			return e
		}
	}
	for name, body := range map[string]string{
		"01_log.json":       `{"log":{"loglevel":"warning","access":"none","error":"none"}}`,
		"02_dns.json":       `{"dns":{"servers":["localhost"]}}`,
		"03_inbounds.json":  `{"inbounds":[{"tag":"local","listen":"127.0.0.1","port":1080,"protocol":"socks","settings":{"udp":true}}]}`,
		"04_outbounds.json": `{"outbounds":[{"tag":"direct","protocol":"freedom","settings":{}},{"tag":"block","protocol":"blackhole","settings":{}},{"tag":"office","protocol":"socks","settings":{"servers":[{"address":"office.example.org","port":1080}]}}]}`,
		"05_routing.json":   `{"routing":{"domainStrategy":"AsIs","rules":[{"type":"field","ip":["geoip:private"],"outboundTag":"direct"},{"type":"field","domain":["domain:example.org","domain:example.com"],"outboundTag":"office"},{"type":"field","domain":["domain:ads.example.net"],"outboundTag":"block"},{"type":"field","network":"tcp,udp","outboundTag":"direct"}]}}`,
		"config.yaml": `mixed-port: 7890
allow-lan: false
mode: rule
log-level: info

proxies:
  - name: Office
    type: socks5
    server: office.example.org
    port: 1080

proxy-groups:
  - name: Work
    type: select
    proxies:
      - Office
      - DIRECT

rules:
  - DOMAIN-SUFFIX,example.org,Work
  - DOMAIN-SUFFIX,example.net,REJECT
  - MATCH,DIRECT
`,
	} {
		core := "xray"
		if name == "config.yaml" {
			core = "mihomo"
		} else {
			var buf bytes.Buffer
			_ = json.Indent(&buf, []byte(body), "", "  ")
			body = buf.String() + "\n"
		}
		path := filepath.Join(p.dir(core), name)
		if _, e := os.Stat(path); os.IsNotExist(e) {
			if e = atomic(path, []byte(body), 0600); e != nil {
				return e
			}
			if name == "05_routing.json" || name == "config.yaml" {
				if e = p.backup(core, name, []byte(body)); e != nil {
					return e
				}
			}
		}
	}
	return nil
}
