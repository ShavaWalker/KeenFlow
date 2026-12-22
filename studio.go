package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type linkedFile struct{ File, Revision, Text string }

// Stage both files together. Serialize all saves, recheck both revisions and
// restore outbounds if the second rename fails.
func (p *panel) savePair(op string, q request) (any, error) {
	pair := q.Pair
	if q.Core != "xray" || pair == nil || pair.File == q.File || !allowed("xray", q.File) || !allowed("xray", pair.File) {
		return nil, errors.New("Укажите два разных файла Xray")
	}
	entries := []linkedFile{{q.File, q.Revision, q.Text}, *pair}
	var paths [2]string
	var old [2][]byte
	var modes [2]os.FileMode
	for i, f := range entries {
		paths[i] = filepath.Join(p.dir("xray"), f.File)
		data, e := readFile(paths[i])
		if e != nil {
			return nil, e
		}
		if sum(data) != f.Revision {
			return nil, fmt.Errorf("%s изменён извне. Откройте файлы заново", f.File)
		}
		old[i] = data
		if e = syntax("xray", []byte(f.Text)); e != nil {
			return nil, fmt.Errorf("%s: %w", f.File, e)
		}
		fi, e := os.Stat(paths[i])
		if e != nil {
			return nil, e
		}
		modes[i] = fi.Mode().Perm()
	}
	if !p.demo && !p.trial {
		if e := p.testCore("xray", q.File, []byte(q.Text), pair); e != nil {
			return nil, e
		}
	}
	if op == "validate" {
		return obj{"ok": true}, nil
	}
	if op != "save" {
		return nil, errors.New("Неизвестная операция")
	}
	for i, f := range entries {
		if !bytes.Equal(old[i], []byte(f.Text)) {
			if e := p.backup("xray", f.File, old[i]); e != nil {
				return nil, e
			}
		}
	}
	for i, f := range entries {
		now, e := readFile(paths[i])
		if e != nil || !bytes.Equal(now, old[i]) {
			return nil, fmt.Errorf("%s изменён за время проверки", f.File)
		}
	}
	wroteFirst := false
	for i, f := range entries {
		if bytes.Equal(old[i], []byte(f.Text)) {
			continue
		}
		if e := atomic(paths[i], []byte(f.Text), modes[i]); e != nil {
			if wroteFirst {
				if err := atomic(paths[0], old[0], modes[0]); err != nil {
					return nil, fmt.Errorf("Не удалось вернуть %s. Восстановите файл из копии перед перезапуском: %w", q.File, err)
				}
			}
			return nil, e
		}
		if i == 0 {
			wroteFirst = true
		}
	}
	p.add("success", "Xray", "Сохранён пул и маршрутизация · "+q.File+" + "+pair.File)
	return obj{"revision": sum([]byte(q.Text)), "routeRevision": sum([]byte(pair.Text))}, nil
}

func (p *panel) geoInfo() []obj {
	list := []obj{}
	if p.demo {
		for i, name := range []string{"geoip.dat", "geosite.dat"} {
			list = append(list, obj{"name": name, "size": []int{18745412, 9045078}[i], "time": time.Now().Add(-24 * time.Hour).Unix()})
		}
		return list
	}
	dir := filepath.Join(p.base, "etc/xray/dat")
	entries, _ := os.ReadDir(dir)
	for _, f := range entries {
		if !strings.HasSuffix(f.Name(), ".dat") || !safeName.MatchString(f.Name()) {
			continue
		}
		if fi, e := f.Info(); e == nil && fi.Mode().IsRegular() {
			list = append(list, obj{"name": f.Name(), "size": fi.Size(), "time": fi.ModTime().Unix()})
		}
	}
	return list
}
func (p *panel) xrayTools(op string, q request) (any, error) {
	if op == "geoUpdate" {
		if p.demo {
			p.add("info", "XKeen", "Демонстрация обновления геобаз")
			return obj{"message": "Деморежим. Загрузка баз не выполнялась."}, nil
		}
		out, e := p.run(75, "xkeen", "-ug")
		if e != nil {
			return nil, e
		}
		p.add("info", "XKeen", "Выполнена команда обновления геобаз")
		return obj{"message": "Выполнена команда xkeen -ug", "detail": out}, nil
	}
	if !allowed("xray", q.File) || (q.ID != "normal" && q.ID != "mobile") {
		return nil, errors.New("Выберите профиль")
	}
	path := filepath.Join(p.data, "profiles", q.ID, q.File)
	if op == "profileGet" {
		b, e := readFile(path)
		if e != nil {
			return nil, errors.New("Этот сценарий ещё не сохранён")
		}
		return obj{"text": string(b)}, nil
	}
	if op != "profileSave" {
		return nil, errors.New("Неизвестная операция")
	}
	b := []byte(q.Text)
	if e := syntax("xray", b); e != nil {
		return nil, e
	}
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return nil, e
	}
	if e := atomic(path, b, 0600); e != nil {
		return nil, e
	}
	p.add("info", "Xray", "Сохранён сценарий "+q.ID+" · "+q.File)
	return obj{"ok": true}, nil
}
