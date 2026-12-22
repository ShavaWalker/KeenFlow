package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type xrayApplied struct{ Signature, Process string }

func (p *panel) xraySignature() string {
	var b strings.Builder
	names := p.files()["xray"]
	if len(names) == 0 {
		return ""
	}
	for _, name := range names {
		raw, err := readFile(filepath.Join(p.dir("xray"), name))
		if err != nil {
			return ""
		}
		b.WriteString(name + ":" + sum(raw) + "\n")
	}
	return sum([]byte(b.String()))
}

// Match both PID and start time, so an external restart invalidates the receipt.
func (p *panel) xrayProcess() string {
	if p.running() != "xray" {
		return ""
	}
	if p.demo {
		return "demo"
	}
	entries, _ := os.ReadDir("/proc")
	result := ""
	for _, e := range entries {
		base := "/proc/" + e.Name()
		if read(base+"/comm") != "xray" {
			continue
		}
		args := strings.Split(read(base+"/cmdline"), "\x00")
		skip := len(args) == 0 || args[0] == ""
		for _, arg := range args {
			if arg == "-test" || arg == "-t" {
				skip = true
			}
		}
		if skip {
			continue
		}
		stat := read(base + "/stat")
		end := strings.LastIndex(stat, ")")
		if end < 0 {
			return ""
		}
		fields := strings.Fields(stat[end+1:])
		if len(fields) < 20 || result != "" {
			return ""
		}
		result = read("/proc/sys/kernel/random/boot_id") + ":" + e.Name() + ":" + fields[19]
	}
	return result
}

func (p *panel) recordXrayApplied(signature string) {
	process := p.xrayProcess()
	if signature == "" || process == "" || signature != p.xraySignature() {
		return
	}
	raw, _ := json.Marshal(xrayApplied{signature, process})
	if err := atomic(filepath.Join(p.data, "xray-applied.json"), raw, 0600); err != nil {
		p.add("warn", "KeenFlow", "Не удалось сохранить статус применения Xray")
	}
}

func (p *panel) xrayConnectionStatus() obj {
	var receipt xrayApplied
	raw, _ := readFile(filepath.Join(p.data, "xray-applied.json"))
	_ = json.Unmarshal(raw, &receipt)
	signature, process := p.xraySignature(), p.xrayProcess()
	return obj{"applied": !p.trial && signature != "" && process != "" && receipt.Signature == signature && receipt.Process == process,
		"running": process != "", "signature": signature}
}

// Called with the operation lock held, so save and restart cannot be interleaved.
func (p *panel) applyXrayConnection(q request, restart func() error) (any, error) {
	if p.trial {
		return nil, errTrial
	}
	if q.Core != "xray" || !allowed("xray", q.File) || q.Pair != nil {
		return nil, errors.New("Выберите файл Xray")
	}
	if _, err := os.Stat(p.marker()); err == nil {
		return nil, errors.New("Сначала завершите переключение ядра")
	}
	selected, err := p.configuredCore()
	if err != nil {
		return nil, err
	}
	if selected != "xray" || p.running() != "xray" {
		return nil, errors.New("Для переключения сервера должен работать Xray")
	}
	if q.Source == "" || q.Source != p.xraySignature() {
		return nil, errors.New("Конфигурация изменилась. Обновите список серверов")
	}
	if err = p.validateCore("xray", false); err != nil {
		return nil, err
	}
	path := filepath.Join(p.dir("xray"), q.File)
	old, err := readFile(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if _, err = p.config("save", q); err != nil {
		return nil, err
	}
	signature := p.xraySignature()
	if err = restart(); err != nil {
		current, readErr := readFile(path)
		if readErr != nil || string(current) != q.Text {
			return nil, errors.New("Ошибка запуска. Файл изменён извне, автоматический откат остановлен. Восстановите резервную копию")
		}
		if restoreErr := atomic(path, old, info.Mode()); restoreErr != nil {
			return nil, fmt.Errorf("Ошибка запуска и восстановления файла: %w", restoreErr)
		}
		if restoreErr := restart(); restoreErr != nil {
			return nil, errors.New("Прежний файл восстановлен, но Xray не запустился. Проверьте журнал XKeen")
		}
		return nil, fmt.Errorf("Переключение отменено, прежний файл восстановлен и Xray запущен: %w", err)
	}
	p.recordXrayApplied(signature)
	return obj{"message": "Подключение применено. Xray перезапущен", "revision": sum([]byte(q.Text))}, nil
}

// Apply an outbound and its routing file as one transaction. This is used by
// subscription imports so a node can never be left in the editor without the
// routing change that points to it.
func (p *panel) applyXrayBundle(q request, restart func() error) (any, error) {
	if p.trial || q.Core != "xray" || q.Pair == nil || q.File == q.Pair.File {
		return nil, errors.New("Выберите два файла Xray")
	}
	if _, err := os.Stat(p.marker()); err == nil {
		return nil, errors.New("Сначала завершите переключение ядра")
	}
	selected, err := p.configuredCore()
	if err != nil {
		return nil, err
	}
	if selected != "xray" || p.running() != "xray" {
		return nil, errors.New("Для применения сервера должен работать Xray")
	}
	if q.Source == "" || q.Source != p.xraySignature() {
		return nil, errors.New("Конфигурация изменилась. Обновите список серверов")
	}
	if err = p.validateCore("xray", false); err != nil {
		return nil, err
	}
	paths := []string{filepath.Join(p.dir("xray"), q.File), filepath.Join(p.dir("xray"), q.Pair.File)}
	old := make([][]byte, 2)
	modes := make([]os.FileMode, 2)
	for i, path := range paths {
		old[i], err = readFile(path)
		if err != nil {
			return nil, err
		}
		info, statErr := os.Stat(path)
		if statErr != nil {
			return nil, statErr
		}
		modes[i] = info.Mode().Perm()
	}
	if _, err = p.savePair("save", q); err != nil {
		return nil, err
	}
	signature := p.xraySignature()
	if err = restart(); err != nil {
		for i, path := range paths {
			if restoreErr := atomic(path, old[i], modes[i]); restoreErr != nil {
				return nil, fmt.Errorf("Ошибка запуска и восстановления %s: %w", filepath.Base(path), restoreErr)
			}
		}
		if restoreErr := restart(); restoreErr != nil {
			return nil, errors.New("Изменения отменены, но Xray не запустился после восстановления. Проверьте журнал XKeen")
		}
		return nil, fmt.Errorf("Переключение отменено, прежняя конфигурация восстановлена: %w", err)
	}
	p.recordXrayApplied(signature)
	return obj{"message": "Сервер добавлен и применён. Xray перезапущен", "revision": sum([]byte(q.Text)), "routeRevision": sum([]byte(q.Pair.Text))}, nil
}
