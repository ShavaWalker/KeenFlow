package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type sample struct {
	T                                   int64
	Down, Up, CPU, RAM                  float64
	Received, Sent, Total, Used, Uptime uint64
}
type event struct {
	T                      int64
	Level, Source, Message string
}
type counters struct{ total, idle, rx, tx uint64 }

func read(path string) string { b, _ := os.ReadFile(path); return strings.TrimSpace(string(b)) }
func num(s string) uint64     { v, _ := strconv.ParseUint(s, 10, 64); return v }
func round(x float64) float64 { return math.Round(x*100) / 100 }
func (p *panel) add(level, src, msg string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append([]event{{time.Now().Unix(), level, src, msg}}, p.events...)
	if len(p.events) > 250 {
		p.events = p.events[:250]
	}
}
func (p *panel) program(name string) string {
	for _, d := range []string{"sbin", "bin"} {
		path := filepath.Join(p.base, d, name)
		if fi, e := os.Stat(path); e == nil && fi.Mode().IsRegular() && fi.Mode()&0111 != 0 {
			return path
		}
	}
	return ""
}

type limited struct{ buf bytes.Buffer }

func (b *limited) Write(x []byte) (int, error) {
	n := len(x)
	if left := 8192 - b.buf.Len(); left > 0 {
		b.buf.Write(x[:min(left, n)])
	}
	return n, nil
}

var colors = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")
var logTime = regexp.MustCompile(`^([0-9]{4}/[0-9]{2}/[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2}|[0-9]{4}-[0-9]{2}-[0-9]{2}[T ][0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]+)?(?:Z|[+-][0-9]{2}:[0-9]{2})?)`)

func nativeLogLevel(line string) string {
	l := strings.ToLower(line)
	switch {
	case strings.Contains(l, "fatal"), strings.Contains(l, "panic"):
		return "fatal"
	case strings.Contains(l, "error"), strings.Contains(l, "failed"):
		return "error"
	case strings.Contains(l, "warn"):
		return "warn"
	case strings.Contains(l, "trace"):
		return "trace"
	case strings.Contains(l, "debug"):
		return "debug"
	default:
		return "info"
	}
}

func nativeLogTime(line string) int64 {
	m := logTime.FindStringSubmatch(line)
	if len(m) < 2 {
		return 0
	}
	for _, layout := range []string{"2006/01/02 15:04:05", time.RFC3339Nano, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, m[1]); err == nil {
			return t.Unix()
		}
	}
	return 0
}

func (p *panel) run(seconds int, name string, args ...string) (string, error) {
	if p.trial {
		return "", errTrial
	}
	path := p.program(name)
	if path == "" {
		return "", fmt.Errorf("%s не найден в /opt/sbin или /opt/bin", name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(seconds)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = append(os.Environ(), "XRAY_LOCATION_ASSET="+filepath.Join(p.base, "etc/xray/dat"))
	cmd.WaitDelay = time.Second
	var output limited
	// XKeen backgrounds the core. A pipe here would be inherited by that
	// process and closed by WaitDelay after the launcher exits.
	if name == "xkeen" && len(args) == 1 && xkeenLifecycle(args[0]) {
		null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
		if err != nil {
			return "", err
		}
		defer null.Close()
		cmd.Stdout, cmd.Stderr = null, null
	} else {
		cmd.Stdout, cmd.Stderr = &output, &output
	}
	e := cmd.Run()
	s := strings.TrimSpace(colors.ReplaceAllString(output.buf.String(), ""))
	if ctx.Err() != nil {
		return s, errors.New("Время ожидания истекло. Проверьте состояние службы")
	}
	if e != nil {
		return s, fmt.Errorf("%s: %v\n%s", name, e, s)
	}
	return s, nil
}

func xkeenLifecycle(action string) bool {
	switch action {
	case "-start", "-stop", "-restart", "-xray", "-mihomo":
		return true
	}
	return false
}

var version = regexp.MustCompile("v?[0-9]+[.][0-9]+[.][0-9]+")

func (p *panel) identify() {
	if p.demo {
		p.cores["xray"] = "26.3.27"
		p.cores["mihomo"] = "1.19.21"
		p.device = "Keenetic Giga"
		p.iface = "ppp0"
		p.demoCore = "xray"
		now := time.Now().Unix()
		p.events = []event{
			{now - 8, "success", "Xray", "Конфигурация успешно проверена"},
			{now - 41, "info", "Mihomo", "Обновлены правила провайдера local-rules"},
			{now - 97, "info", "XKeen", "Запущено ядро Xray"},
			{now - 186, "warn", "Xray", "Долгий ответ DNS-сервера · 824 мс"},
			{now - 300, "success", "KeenFlow", "Создана резервная копия 05_routing.json"},
			{now - 650, "info", "XKeen", "Служба остановлена"},
		}
		for i := 1200; i > 0; i-- {
			p.samples = append(p.samples, demoPoint(now-int64(i*3)))
		}
		return
	}
	p.device = read("/proc/sys/kernel/hostname")
	if p.device == "" {
		p.device = "Keenetic"
	}
	if p.iface == "" {
		for _, l := range strings.Split(read("/proc/net/route"), "\n") {
			f := strings.Fields(l)
			if len(f) > 3 && f[1] == "00000000" && f[0] != "lo" {
				p.iface = f[0]
				break
			}
		}
	}
	if p.iface == "" {
		p.iface = "br0"
	}
	for name, arg := range map[string]string{"xray": "version", "mihomo": "-v"} {
		if p.program(name) == "" {
			continue
		}
		if p.trial {
			p.cores[name] = "установлено"
			continue
		}
		out, _ := p.run(4, name, arg)
		v := strings.TrimPrefix(version.FindString(out), "v")
		if v == "" {
			v = "—"
		}
		p.cores[name] = v
	}
}
func demoPoint(t int64) sample {
	x := float64(t%86400) / 3
	wave := func(y float64) float64 {
		return math.Sin(y*.39)*.8 + math.Sin(y*.12)*1.2 + math.Sin(y*.77)*.51 + math.Cos(y*1.6)*.32 + math.Sin(y*.054)*.48
	}
	down := math.Max(4, 44+wave(x)*14+7*math.Sin(x*2.35))
	up := math.Max(1, 12+wave(x+14)*4.3+2*math.Sin(x*2.3))
	ram := round(51 + wave(x*.5)*2)
	return sample{t, round(down), round(up), round(21 + wave(x+9)*5), ram, 26834761234 + uint64(t%3600)*4113111, 4613261033 + uint64(t%3600)*850754, 512 << 20, uint64(ram*5.12) * (1 << 20), 273604 + uint64(t%3600)}
}
func measure(iface string, prev counters, seconds float64) (sample, counters) {
	var c counters
	s := sample{T: time.Now().Unix()}
	fields := strings.Fields(strings.SplitN(read("/proc/stat"), "\n", 2)[0])
	if len(fields) > 5 {
		for _, v := range fields[1:min(9, len(fields))] {
			c.total += num(v)
		}
		c.idle = num(fields[4]) + num(fields[5])
	}
	if prev.total > 0 && c.total > prev.total && c.idle >= prev.idle {
		s.CPU = round(math.Max(0, 100-100*float64(c.idle-prev.idle)/float64(c.total-prev.total)))
	}
	values := map[string]uint64{}
	for _, l := range strings.Split(read("/proc/meminfo"), "\n") {
		f := strings.Fields(l)
		if len(f) >= 2 {
			values[f[0]] = num(f[1]) * 1024
		}
	}
	s.Total = values["MemTotal:"]
	free := values["MemAvailable:"]
	if free == 0 {
		free = values["MemFree:"] + values["Cached:"] + values["Buffers:"]
	}
	if s.Total > 0 && free <= s.Total {
		s.Used = s.Total - free
		s.RAM = round(100 * float64(s.Used) / float64(s.Total))
	}
	s.Uptime = num(strings.SplitN(read("/proc/uptime"), ".", 2)[0])
	for _, l := range strings.Split(read("/proc/net/dev"), "\n") {
		f := strings.Fields(l)
		if len(f) > 9 && f[0] == iface+":" {
			c.rx = num(f[1])
			c.tx = num(f[9])
			break
		}
	}
	s.Received = c.rx
	s.Sent = c.tx
	if prev.total > 0 && seconds > 0 && c.rx >= prev.rx && c.tx >= prev.tx {
		s.Down = round(float64(c.rx-prev.rx) * 8 / seconds / 1e6)
		s.Up = round(float64(c.tx-prev.tx) * 8 / seconds / 1e6)
	}
	return s, c
}
func (p *panel) monitor(done <-chan struct{}) {
	var prev counters
	last := time.Now()
	for {
		now := time.Now()
		var s sample
		if p.demo {
			s = demoPoint(now.Unix())
		} else {
			s, prev = measure(p.iface, prev, now.Sub(last).Seconds())
		}
		last = now
		p.mu.Lock()
		p.samples = append(p.samples, s)
		if len(p.samples) > 1201 {
			p.samples = p.samples[1:]
		}
		p.mu.Unlock()
		select {
		case <-time.After(3 * time.Second):
		case <-done:
			return
		}
	}
}
func (p *panel) running() string {
	if p.demo {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.demoCore
	}
	names, _ := os.ReadDir("/proc")
	active := ""
	for _, d := range names {
		if num(d.Name()) == 0 {
			continue
		}
		s := read("/proc/" + d.Name() + "/comm")
		if s == "xray" || s == "mihomo" {
			// Ignore native config validators and defunct processes.
			args := strings.Split(read("/proc/"+d.Name()+"/cmdline"), "\x00")
			if args[0] == "" {
				continue
			}
			testing := false
			for _, a := range args {
				if a == "-test" || a == "-t" {
					testing = true
					break
				}
			}
			if testing {
				continue
			}
			if active != "" && active != s {
				return "both"
			}
			active = s
		}
	}
	return active
}
func (p *panel) status(period string) obj {
	active := p.running()
	p.mu.Lock()
	defer p.mu.Unlock()
	if (active == "xray" || active == "mihomo") && !p.switches.view.Busy {
		p.selected = active
	}
	stride := map[string]int{"15": 3, "60": 12}[period]
	if stride == 0 {
		stride = 1
	}
	history := [][5]float64{}
	var current sample
	n := len(p.samples)
	if n > 0 {
		current = p.samples[n-1]
	}
	for i := max(n-stride*100, 0); i < n; i += stride {
		set := p.samples[i:min(i+stride, n)]
		row := [5]float64{float64(set[len(set)-1].T)}
		for _, s := range set {
			row[1] += s.Down
			row[2] += s.Up
			row[3] += s.CPU
			row[4] += s.RAM
		}
		for j := 1; j < 5; j++ {
			row[j] = round(row[j] / float64(len(set)))
		}
		history = append(history, row)
	}
	cores := make(map[string]string, len(p.cores))
	for k, v := range p.cores {
		cores[k] = v
	}
	return obj{"switch": p.switches.status(), "active": active, "selected": p.selected, "cores": cores, "device": p.device, "demo": p.demo, "iface": p.iface, "history": history, "current": current, "events": p.events[:min(5, len(p.events))], "trial": p.trial, "service": !p.trial && (p.demo || p.program("xkeen") != "")}
}
func (p *panel) service(action string, applyRecovery ...bool) (any, error) {
	if action != "start" && action != "stop" && action != "restart" {
		return nil, errors.New("Команда недоступна")
	}
	pending := false
	if b, err := os.ReadFile(p.marker()); !os.IsNotExist(err) {
		var pair corePair
		if err != nil || len(applyRecovery) == 0 || !applyRecovery[0] || action != "restart" ||
			json.Unmarshal(b, &pair) != nil || pair.From != "xray" || pair.To != "xray" {
			return nil, errors.New("Сначала завершите возврат прежнего ядра")
		}
		pending = true
	}
	active := p.running()
	if active == "both" {
		return nil, errors.New("Запущены оба ядра. Сначала проверьте состояние XKeen")
	}
	driver := p.control(false)
	target, err := driver.selected()
	if err != nil && action != "stop" {
		return nil, err
	}
	if active != "" && target != "" && active != target {
		return nil, errors.New("Запущенное ядро не совпадает с выбором XKeen. Проверьте конфигурацию автозапуска")
	}
	if action != "stop" {
		if err = driver.validate(target, false); err != nil {
			return nil, err
		}
		if driver.probe != nil {
			if err = driver.probe(target); err != nil {
				return nil, err
			}
		}
	}
	if action == "stop" {
		target = ""
	}
	previous := active
	if pending {
		if target != "xray" || (active != "" && active != "xray") {
			return nil, errors.New("Состояние Xray изменилось во время восстановления")
		}
		previous = "xray"
	}
	pair := corePair{previous, previous}
	checkpoint := action != "stop" && previous != ""
	if checkpoint && !pending {
		if err = p.checkpoint(pair); err != nil {
			return nil, err
		}
	}
	recoveryPending := func(message string) {
		if !checkpoint {
			if err := p.checkpoint(pair); err != nil {
				p.add("error", "XKeen", err.Error())
			}
		}
		p.newSwitch(pair)
		p.phase("retry", message)
	}
	signature := ""
	if target == "xray" {
		signature = p.xraySignature()
	}
	if err = driver.command(action); err == nil {
		err = driver.stable(target)
		if err == nil && target != "" && driver.ready != nil {
			err = driver.ready(target)
		}
	}
	if err != nil {
		if previous != "" {
			// Restore only the previously running core. An untested alternative
			// must never be selected automatically after a failed restart.
			if recoveryErr := driver.restore(previous); recoveryErr == nil {
				if checkpoint {
					if removeErr := os.Remove(p.marker()); removeErr != nil && !os.IsNotExist(removeErr) {
						recoveryPending("Ядро восстановлено. Не удалось завершить восстановление на диске")
						return nil, removeErr
					}
				}
				message := fmt.Sprintf("%s. Восстановлено ядро %s", err, coreName(previous))
				p.add("error", "XKeen", message)
				return nil, errors.New(message)
			} else {
				err = fmt.Errorf("%s. Возврат %s не подтверждён: %w", err, coreName(previous), recoveryErr)
				recoveryPending(err.Error())
			}
		}
		p.add("error", "XKeen", err.Error())
		return nil, err
	}
	if checkpoint {
		if err = os.Remove(p.marker()); err != nil && !os.IsNotExist(err) {
			recoveryPending("Не удалось завершить запись состояния на диске")
			return nil, err
		}
	}
	if pending {
		p.mu.Lock()
		p.switches = coreSwitch{}
		p.mu.Unlock()
	}
	msg := map[string]string{"stop": "Служба остановлена", "start": "Запущено ядро " + coreName(target), "restart": "Перезапущено ядро " + coreName(target)}[action]
	p.add("success", "XKeen", msg)
	if target == "xray" {
		p.recordXrayApplied(signature)
	}
	return obj{"message": msg}, nil
}
func (p *panel) logs(src string) (any, error) {
	if src == "panel" || src == "" {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.events, nil
	}
	path := map[string]string{"access": "xray/access.log", "error": "xray/error.log", "mihomo": "mihomo.log", "xkeen": "xkeen-detached.log"}[src]
	if path == "" {
		return nil, errors.New("Выберите журнал")
	}
	if p.demo {
		a := []event{}
		for i := 0; i < 32; i++ {
			m := map[string]string{"access": "192.168.1.24 → example.com:443 [direct]", "error": "DNS lookup timeout · example.org", "mihomo": "[TCP] 192.168.1.12 → example.org:443 match DIRECT", "xkeen": "Проверка состояния службы завершена"}[src]
			level := "info"
			if src == "error" {
				level = "warn"
			}
			a = append(a, event{time.Now().Unix() - int64(i*49), level, filepath.Base(path), m})
		}
		return a, nil
	}
	file := filepath.Join(p.base, "var/log", path)
	fi, e := os.Lstat(file)
	if e != nil || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("Журнал %s не найден. Проверьте, включена ли запись в этот файл", file)
	}
	f, e := os.Open(file)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	start := max(0, fi.Size()-128*1024)
	if _, e = f.Seek(start, 0); e != nil {
		return nil, e
	}
	b, e := io.ReadAll(io.LimitReader(f, 128*1024))
	if e != nil {
		return nil, e
	}
	lines := strings.Split(strings.TrimSpace(colors.ReplaceAllString(string(b), "")), "\n")
	if start > 0 && len(lines) > 0 {
		lines = lines[1:]
	}
	a := []event{}
	for i := len(lines) - 1; i >= 0 && len(a) < 300; i-- {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		a = append(a, event{nativeLogTime(lines[i]), nativeLogLevel(lines[i]), filepath.Base(path), lines[i]})
	}
	return a, nil
}
