package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

func coreName(key string) string {
	switch key {
	case "xray":
		return "Xray"
	case "mihomo":
		return "Mihomo"
	}
	return ""
}

var errCoreTraffic = errors.New("HTTPS через локальный прокси не отвечает")

var initName = regexp.MustCompile("^S[0-9]+xkeen$")
var clientName = regexp.MustCompile("(?m)^[ \t]*name_client=[\"']?(xray|mihomo)[\"']?[ \t]*(?:#.*)?\r?$")

// Read XKeen's own selector. Never edit its service scripts.
func (p *panel) configuredCore() (string, error) {
	if p.demo {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.selected, nil
	}
	dir := filepath.Join(p.base, "etc/init.d")
	entries, e := os.ReadDir(dir)
	if e != nil {
		return "", errors.New("Не удалось прочитать каталог автозапуска Entware")
	}
	var name string
	for _, f := range entries {
		if !initName.MatchString(f.Name()) {
			continue
		}
		if name != "" {
			return "", errors.New("Найдено несколько служб XKeen. Проверьте /opt/etc/init.d")
		}
		b, e := os.ReadFile(filepath.Join(dir, f.Name()))
		matches := clientName.FindAllSubmatch(b, 2)
		if e != nil || len(matches) != 1 {
			return "", errors.New("Не удалось определить name_client в " + f.Name() + ". Проверьте версию XKeen")
		}
		name = string(matches[0][1])
	}
	if name == "" {
		return "", errors.New("Не найден файл автозапуска S…xkeen в /opt/etc/init.d. Выбор ядра не подтверждён")
	}
	return name, nil
}
func transparentMihomo(b []byte) bool {
	var conf map[string]any
	if yaml.Unmarshal(b, &conf) != nil {
		return false
	}
	port := func(x any) bool { n, e := strconv.Atoi(fmt.Sprint(x)); return e == nil && n > 0 && n <= 65535 }
	if port(conf["redir-port"]) || port(conf["tproxy-port"]) {
		return true
	}
	entries, _ := conf["listeners"].([]any)
	for _, raw := range entries {
		v, _ := raw.(map[string]any)
		if (v["type"] == "redir" || v["type"] == "tproxy") && port(v["port"]) {
			return true
		}
	}
	return false
}
func (p *panel) validateCore(target string, incoming bool) error {
	label := coreName(target)
	if label == "" || p.installedVersion(target) == "" {
		return errors.New("Ядро не найдено. Проверьте установку XKeen")
	}
	if !p.demo && (p.program("xkeen") == "" || p.program(target) == "") {
		return errors.New("Нет исполняемого файла XKeen или " + label)
	}
	files := p.files()[target]
	if target == "mihomo" {
		files = []string{"config.yaml"}
	}
	if len(files) == 0 {
		return errors.New("Нет конфигурации " + label)
	}
	for _, name := range files {
		path, e := p.filePath(target, name)
		if e != nil {
			return fmt.Errorf("%s · %s · %w", label, name, e)
		}
		b, e := readFile(path)
		if e != nil {
			return fmt.Errorf("%s · %s · %w", label, name, e)
		}
		if e = syntax(target, b); e != nil {
			return fmt.Errorf("%s не принимает %s. Нажмите «Проверить» в редакторе %s", label, name, label)
		}
		if target == "mihomo" && !p.demo {
			if p.program("yq") == "" {
				return errors.New("Нет yq в Entware. XKeen использует его для чтения конфигурации Mihomo")
			}
			if incoming && !transparentMihomo(b) {
				return errors.New("В config.yaml нет redir-port, tproxy-port или входа redir/tproxy в listeners. Проверьте режим перехвата XKeen")
			}
			if p.trial {
				continue
			}
			if _, e = p.run(12, "yq", "-o=json", ".", path); e != nil {
				return errors.New("yq не прочитал config.yaml. Проверьте YAML и версию yq")
			}
		}
	}
	if !p.demo && !p.trial {
		if err := p.testCore(target, "", nil); err != nil {
			return fmt.Errorf("Проверка %s не прошла. Откройте редактор %s и нажмите «Проверить» для подробностей", label, label)
		}
	}
	return nil
}

// XKeen removes its transparent-proxy firewall hook before starting a core.
// A live process alone is therefore not enough to call a restart successful:
// clients can still lose all traffic when the hook was not rebuilt.
func (p *panel) coreReady(target string) error {
	if target == "" {
		return errors.New("Ядро не выбрано")
	}
	if p.running() != target {
		return errors.New("Процесс " + coreName(target) + " не запущен")
	}
	if p.demo || p.trial {
		return nil
	}
	ports, err := p.configuredPorts(target)
	if err != nil {
		return err
	}
	if err = p.firewallReady(target, ports); err != nil {
		return err
	}
	proxy := ""
	if ports.http != 0 {
		proxy = "http://127.0.0.1:" + strconv.Itoa(ports.http)
	} else if ports.socks != 0 {
		proxy = "socks5h://127.0.0.1:" + strconv.Itoa(ports.socks)
	}
	if proxy != "" && !proxyHTTPSReady(proxy) {
		return fmt.Errorf("%s · %w", coreName(target), errCoreTraffic)
	}
	return nil
}

func (p *panel) diagnose() obj {
	selected, e := p.configuredCore()
	status := "Настроен " + coreName(selected)
	if e != nil {
		status = e.Error()
	}
	result := obj{"active": p.running(), "selector": status, "xkeen": p.demo || p.program("xkeen") != "", "yq": p.demo || p.program("yq") != ""}
	for _, k := range []string{"xray", "mihomo"} {
		if err := p.validateCore(k, true); err != nil {
			result[k] = err.Error()
		} else if p.trial {
			result[k] = "Синтаксис копии проверен без запуска ядра"
		} else if p.demo {
			result[k] = "Синтаксис тестовых файлов проверен"
		} else {
			result[k] = "Ядро приняло конфигурацию"
		}
	}
	return result
}

type coreDriver struct {
	active                      func() string
	selected                    func() (string, error)
	validate                    func(string, bool) error
	probe                       func(string) error
	ready                       func(string) error
	command                     func(string) error
	settle, timeLimit, interval time.Duration
}

func (p *panel) control(simulate bool) coreDriver {
	d := coreDriver{active: p.running, selected: p.configuredCore, validate: p.validateCore,
		probe: func(target string) error {
			if target == "mihomo" {
				return p.probeMihomo()
			}
			return nil
		}, ready: p.coreReady, settle: 4 * time.Second, timeLimit: 16 * time.Second, interval: 500 * time.Millisecond}
	fail := simulate && p.demo
	if p.demo {
		d.settle = 350 * time.Millisecond
		d.timeLimit = time.Second
		d.interval = 50 * time.Millisecond
	}
	d.command = func(action string) error {
		if !p.demo {
			commands := []string{"-" + action}
			// XKeen's own UI restarts in two steps. The -start path also
			// flushes the route cache; the standalone -restart path does not.
			if action == "restart" {
				commands = []string{"-stop", "-start"}
			}
			for _, command := range commands {
				_, err := p.run(70, "xkeen", command)
				if err != nil {
					message := "Ошибка команды xkeen " + command
					if strings.Contains(err.Error(), "Время ожидания") {
						message += ". Истекло время ожидания"
					}
					return errors.New(message + ". Проверьте журнал XKeen")
				}
			}
			return nil
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		switch action {
		case "xray", "mihomo":
			p.selected = action
			p.demoCore = ""
		case "start", "restart":
			if fail {
				fail = false
				return errors.New("Демо · ошибка запуска " + coreName(p.selected))
			}
			p.demoCore = p.selected
		case "stop":
			p.demoCore = ""
		}
		return nil
	}
	return d
}
func (d coreDriver) stable(target string) error {
	until := time.Now().Add(d.timeLimit)
	var first time.Time
	for {
		current := d.active()
		if current == target {
			if first.IsZero() {
				first = time.Now()
			}
			if time.Since(first) >= d.settle {
				if target != "" {
					selected, e := d.selected()
					if e != nil {
						return e
					}
					if target != selected {
						return errors.New("Выбор ядра XKeen не совпадает с запущенным процессом")
					}
				}
				return nil
			}
		} else if current == "both" || !first.IsZero() {
			break
		}
		if time.Now().After(until) {
			break
		}
		time.Sleep(d.interval)
	}
	if target == "" {
		return errors.New("Не удалось подтвердить остановку XKeen")
	}
	return errors.New("Не удалось подтвердить устойчивый запуск " + coreName(target))
}

// Some XKeen releases just select the core and stop the previous process.
// Start the selected core only if no managed process is running.
func (d coreDriver) activate(target string) error {
	current, e := d.selected()
	if e != nil {
		return e
	}
	if current != target {
		if e = d.command(target); e != nil {
			return e
		}
		if current, e = d.selected(); e != nil || current != target {
			return errors.New("XKeen не подтвердил выбор " + coreName(target))
		}
	}
	actual := d.active()
	if actual == "" {
		if e = d.command("start"); e != nil {
			return e
		}
	} else if actual != target {
		return errors.New("Остался другой процесс. Параллельный запуск отменён")
	}
	if e = d.stable(target); e != nil {
		return e
	}
	if d.ready != nil {
		return d.ready(target)
	}
	return nil
}

// A process may survive while XKeen's firewall hook has been removed. Rebuild
// it with the normal stop/start path unless the entire previous state verifies.
func (d coreDriver) restore(target string) error {
	if coreName(target) == "" {
		return errors.New("Нет предыдущего ядра")
	}
	selected, err := d.selected()
	if err != nil {
		return err
	}
	active := d.active()
	if active == "both" {
		return errors.New("Обнаружены оба процесса. Автоматический возврат остановлен")
	}
	if active == target && selected == target && d.ready != nil {
		err = d.ready(target)
		if err == nil || errors.Is(err, errCoreTraffic) {
			// A failed external request does not justify stopping an otherwise
			// running core with verified firewall rules.
			return err
		}
	}
	if active != "" {
		err = d.command("stop")
		if d.active() != "" {
			if err != nil {
				return err
			}
			return errors.New("Не удалось остановить процесс перед возвратом")
		}
	}
	return d.activate(target)
}
