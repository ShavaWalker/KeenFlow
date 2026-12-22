package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/tidwall/jsonc"
)

var mihomoLogLevel = regexp.MustCompile(`(?m)^([ \t]*log-level[ \t]*:[ \t]*)([^#\r\n]*)(.*)$`)

func logCore(source string) string {
	switch source {
	case "xray", "access", "error":
		return "xray"
	case "mihomo":
		return "mihomo"
	default:
		return ""
	}
}

func logLevelAllowed(core, level string) bool {
	level = strings.ToLower(level)
	if core == "xray" {
		return map[string]bool{"none": true, "error": true, "warning": true, "info": true, "debug": true}[level]
	}
	return map[string]bool{"silent": true, "error": true, "warn": true, "info": true, "debug": true}[level]
}

func (p *panel) logConfig(source string) (obj, error) {
	core := logCore(source)
	if core == "" {
		return nil, errors.New("Настройка записи доступна для журналов Xray и Mihomo")
	}
	if p.demo {
		level := "warning"
		if core == "mihomo" {
			level = "info"
		}
		return obj{"core": core, "level": level, "enabled": true}, nil
	}
	if core == "xray" {
		path := filepath.Join(p.dir(core), "01_log.json")
		b, err := readFile(path)
		if err != nil {
			return nil, err
		}
		var root map[string]any
		if err = json.Unmarshal(jsonc.ToJSON(b), &root); err != nil {
			return nil, fmt.Errorf("Не удалось прочитать 01_log.json: %w", err)
		}
		log, _ := root["log"].(map[string]any)
		level, _ := log["loglevel"].(string)
		access, _ := log["access"].(string)
		errorPath, _ := log["error"].(string)
		if level == "" {
			level = "warning"
		}
		return obj{"core": core, "level": level, "enabled": (access != "" && access != "none") || (errorPath != "" && errorPath != "none"), "access": access, "error": errorPath}, nil
	}

	configPath, err := p.filePath(core, "config.yaml")
	if err != nil {
		return nil, err
	}
	b, err := readFile(configPath)
	if err != nil {
		return nil, err
	}
	m := mihomoLogLevel.FindSubmatch(b)
	level := "info"
	if len(m) > 2 {
		level = strings.TrimSpace(string(m[2]))
	}
	return obj{"core": core, "level": level, "enabled": level != "silent"}, nil
}

func (p *panel) logControl(q request) (obj, error) {
	core := logCore(q.Source)
	if core == "" {
		return nil, errors.New("Выберите журнал Xray или Mihomo")
	}
	level := strings.ToLower(strings.TrimSpace(q.Level))
	if q.Action == "disable" {
		if core == "xray" {
			level = "none"
		} else {
			level = "silent"
		}
	}
	if !logLevelAllowed(core, level) {
		return nil, errors.New("Недопустимый уровень логирования")
	}
	if p.demo {
		return obj{"message": "В деморежиме настройки записи не меняют роутер"}, nil
	}
	if core == "xray" {
		path := filepath.Join(p.dir(core), "01_log.json")
		old, err := readFile(path)
		if err != nil {
			return nil, err
		}
		var root map[string]any
		if err = json.Unmarshal(jsonc.ToJSON(old), &root); err != nil {
			return nil, fmt.Errorf("Не удалось прочитать 01_log.json: %w", err)
		}
		log, ok := root["log"].(map[string]any)
		if !ok {
			log = map[string]any{}
			root["log"] = log
		}
		log["loglevel"] = level
		if level == "none" {
			log["access"], log["error"] = "none", "none"
		} else {
			log["access"] = filepath.Join(p.base, "var/log/xray/access.log")
			log["error"] = filepath.Join(p.base, "var/log/xray/error.log")
			if err = os.MkdirAll(filepath.Dir(filepath.Join(p.base, "var/log/xray/access.log")), 0700); err != nil {
				return nil, err
			}
		}
		candidate, err := json.MarshalIndent(root, "", "  ")
		if err != nil {
			return nil, err
		}
		candidate = append(candidate, '\n')
		if _, err = p.config("save", request{Core: core, File: "01_log.json", Text: string(candidate), Revision: sum(old)}); err != nil {
			return nil, err
		}
		return obj{"message": "Настройки записи Xray сохранены. Перезапустите Xray для применения.", "level": level, "enabled": level != "none"}, nil
	}

	path, err := p.filePath(core, "config.yaml")
	if err != nil {
		return nil, err
	}
	old, err := readFile(path)
	if err != nil {
		return nil, err
	}
	original := append([]byte(nil), old...)
	value := []byte(level)
	if mihomoLogLevel.Match(old) {
		candidate := mihomoLogLevel.ReplaceAllFunc(old, func(line []byte) []byte {
			parts := mihomoLogLevel.FindSubmatch(line)
			return append(append(append([]byte{}, parts[1]...), value...), parts[3]...)
		})
		old = candidate
	} else {
		old = append(append(old, '\n'), []byte("log-level: "+level+"\n")...)
	}
	if _, err = p.config("save", request{Core: core, File: "config.yaml", Text: string(old), Revision: sum(original)}); err != nil {
		return nil, err
	}
	return obj{"message": "Настройки записи Mihomo сохранены. Перезапустите Mihomo для применения.", "level": level, "enabled": level != "silent"}, nil
}
