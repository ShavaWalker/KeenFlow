package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"debug/elf"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const maxUpdateDownload int64 = 128 << 20
const maxUpdateBinary int64 = 160 << 20

func updateHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 || req.URL.Scheme != "https" {
			return errors.New("Недопустимое перенаправление")
		}
		switch strings.ToLower(req.URL.Hostname()) {
		case "github.com", "api.github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com", "github-releases.githubusercontent.com":
			return nil
		}
		return errors.New("Недопустимый адрес загрузки")
	}}
}
func (p *panel) mipsFloat() string {
	if runtime.GOARCH != "mips" && runtime.GOARCH != "mipsle" {
		return ""
	}
	info, err := buildinfo.ReadFile(p.program("mihomo"))
	if err != nil {
		return ""
	}
	for _, s := range info.Settings {
		if s.Key == "GOMIPS" {
			return s.Value
		}
	}
	return ""
}
func fileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func copyBounded(dst string, src io.Reader, limit int64, mode os.FileMode, deferSync ...bool) (int64, error) {
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, io.LimitReader(src, limit+1))
	if err == nil && (n == 0 || n > limit) {
		err = errors.New("Недопустимый размер файла")
	}
	if err == nil && (len(deferSync) == 0 || !deferSync[0]) {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(dst)
	}
	return n, err
}
func copyRegular(src, dst string, limit int64, mode os.FileMode, deferSync ...bool) (int64, error) {
	f, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > limit {
		return 0, errors.New("Недопустимый файл")
	}
	if st.Size() == 0 {
		return 0, os.WriteFile(dst, nil, mode)
	}
	return copyBounded(dst, f, limit, mode, deferSync...)
}
func downloadAsset(a releaseAsset, dst string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "KeenFlow/"+panelVersion)
	resp, err := updateHTTPClient(4 * time.Minute).Do(req)
	if err != nil {
		return errors.New("Не удалось скачать архив с GitHub")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Загрузка GitHub вернула HTTP %d", resp.StatusCode)
	}
	n, err := copyBounded(dst, resp.Body, min(a.Size, maxUpdateDownload), 0600)
	if err != nil || n != a.Size {
		return errors.New("Архив скачан не полностью")
	}
	hash, err := fileHash(dst)
	if err != nil || "sha256:"+hash != strings.ToLower(a.Digest) {
		return errors.New("SHA-256 архива не совпал с GitHub")
	}
	return nil
}
func extractBinary(archive, dst, component, arch string) error {
	switch component {
	case "xray":
		z, err := zip.OpenReader(archive)
		if err != nil {
			return err
		}
		defer z.Close()
		for _, f := range z.File {
			if f.Name != "xray" || !f.Mode().IsRegular() || f.UncompressedSize64 > uint64(maxUpdateBinary) {
				continue
			}
			r, err := f.Open()
			if err != nil {
				return err
			}
			defer r.Close()
			_, err = copyBounded(dst, r, maxUpdateBinary, 0700)
			return err
		}
	case "panel", "mihomo":
		f, err := os.Open(archive)
		if err != nil {
			return err
		}
		defer f.Close()
		g, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		defer g.Close()
		if component == "mihomo" {
			_, err = copyBounded(dst, g, maxUpdateBinary, 0700)
			return err
		}
		tr := tar.NewReader(io.LimitReader(g, 256<<20))
		for count := 0; count < 10000; count++ {
			h, err := tr.Next()
			if err != nil {
				break
			}
			if h.Name == "keenflow/bin/keenflow-"+arch && h.Typeflag == tar.TypeReg && h.Size > 0 && h.Size <= maxUpdateBinary {
				_, err = copyBounded(dst, tr, maxUpdateBinary, 0700)
				return err
			}
		}
	}
	return errors.New("В архиве нет подходящего исполняемого файла")
}
func checkELF(path, arch string) error {
	f, err := elf.Open(path)
	if err != nil {
		return errors.New("Файл не является Linux ELF")
	}
	defer f.Close()
	type target struct {
		machine elf.Machine
		class   elf.Class
		data    elf.Data
	}
	want, ok := map[string]target{
		"arm64": {elf.EM_AARCH64, elf.ELFCLASS64, elf.ELFDATA2LSB}, "arm": {elf.EM_ARM, elf.ELFCLASS32, elf.ELFDATA2LSB},
		"mips": {elf.EM_MIPS, elf.ELFCLASS32, elf.ELFDATA2MSB}, "mipsle": {elf.EM_MIPS, elf.ELFCLASS32, elf.ELFDATA2LSB},
	}[arch]
	if !ok || f.Machine != want.machine || f.Class != want.class || f.Data != want.data || (f.Type != elf.ET_EXEC && f.Type != elf.ET_DYN) {
		return errors.New("Архитектура бинарника не соответствует роутеру")
	}
	return nil
}

func (p *panel) stageMihomoCheck(dir string) error {
	budget, count := int64(512<<20), 0
	src := p.dir("mihomo")
	if err := snapshotTree(src, dir, &budget, &count, true); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := strings.ToLower(entry.Name())
		if entry.IsDir() || (!strings.HasSuffix(name, ".dat") && !strings.HasSuffix(name, ".mmdb")) {
			continue
		}
		path := resolved(filepath.Join(src, entry.Name()))
		if path == "" || filepath.Dir(path) != resolved(src) {
			return errors.New("Недопустимый путь геобазы Mihomo")
		}
		n, err := copyRegular(path, filepath.Join(dir, entry.Name()), budget, 0600, true)
		if err != nil {
			return err
		}
		budget -= n
	}
	return nil
}

// Copy only files from the chosen tree. Symlinks may resolve within that tree.
func snapshotTree(src, dst string, budget *int64, count *int, skipGenerated ...bool) error {
	root, err := filepath.EvalSymlinks(src)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if len(skipGenerated) > 0 && skipGenerated[0] && path != root {
			name := strings.ToLower(entry.Name())
			if entry.IsDir() && (name == "backup" || name == "backups" || name == ".cache" ||
				name == "rule-sets" || name == "rule_providers" || name == "proxy_providers" ||
				name == "providers" || name == "oisd" || name == "re-filter" || name == "rules" ||
				name == "ruleset" || name == "ui" || name == "zashboard") {
				return filepath.SkipDir
			}
			if !entry.IsDir() && (strings.HasSuffix(name, ".dat") || strings.HasSuffix(name, ".mmdb") ||
				strings.HasSuffix(name, ".db") || strings.HasSuffix(name, ".db-wal") || strings.HasSuffix(name, ".db-shm")) {
				return nil
			}
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		out := filepath.Join(dst, rel)
		if entry.IsDir() {
			return os.MkdirAll(out, 0700)
		}
		actual := path
		if entry.Type()&os.ModeSymlink != 0 {
			actual, err = filepath.EvalSymlinks(path)
			if err != nil {
				return err
			}
			r, err := filepath.Rel(root, actual)
			if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) || filepath.IsAbs(r) {
				return errors.New("Ссылка выходит за каталог конфигурации")
			}
		}
		st, err := os.Stat(actual)
		if err != nil || !st.Mode().IsRegular() || st.Size() > *budget || *count >= 5000 {
			return errors.New("Снимок превышает предел или содержит неподдерживаемый файл")
		}
		if err = os.MkdirAll(filepath.Dir(out), 0700); err != nil {
			return err
		}
		// Empty files are valid configuration artifacts.
		if st.Size() == 0 {
			err = os.WriteFile(out, nil, 0600)
		} else {
			_, err = copyRegular(actual, out, *budget, 0600, true)
		}
		if err == nil {
			*budget -= st.Size()
			*count++
		}
		return err
	})
}

func (p *panel) snapshotUpdate(id, component, target, init, current string) (string, error) {
	if !updateID.MatchString(id) {
		return "", errors.New("Некорректный идентификатор снимка")
	}
	root := filepath.Join(p.data, "update-backups", id)
	if err := os.MkdirAll(filepath.Dir(root), 0700); err != nil {
		return "", err
	}
	if err := os.Mkdir(root, 0700); err != nil {
		return "", err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(root)
		}
	}()
	if _, err := copyRegular(target, filepath.Join(root, "binary"), maxUpdateBinary, 0700); err != nil {
		return "", err
	}
	budget, count := int64(512<<20), 0
	for _, item := range []struct {
		src, dst string
		skip     bool
	}{
		{p.dir("xray"), "config/xray", false}, {p.dir("mihomo"), "config/mihomo", true},
		{filepath.Join(p.data, "subscriptions"), "panel/subscriptions", false}, {filepath.Join(p.data, "profiles"), "panel/profiles", false},
	} {
		if err := snapshotTree(item.src, filepath.Join(root, filepath.FromSlash(item.dst)), &budget, &count, item.skip); err != nil {
			return "", err
		}
	}
	for _, item := range []struct{ src, dst string }{
		{init, "panel-init"}, {p.xkeenInit(), "xkeen-init"},
		{filepath.Join(p.data, "access.sha256"), "panel/access.sha256"}, {filepath.Join(p.data, "local.key"), "panel/local.key"},
		{filepath.Join(p.data, "local.crt"), "panel/local.crt"}, {filepath.Join(p.data, "listen"), "panel/listen"},
		{filepath.Join(p.data, "iface"), "panel/iface"}, {filepath.Join(p.data, "xray-applied.json"), "panel/xray-applied.json"},
	} {
		if item.src == "" {
			continue
		}
		if _, err := os.Stat(item.src); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return "", err
		}
		dst := filepath.Join(root, filepath.FromSlash(item.dst))
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return "", err
		}
		if _, err := copyRegular(item.src, dst, 8<<20, 0600, true); err != nil {
			return "", err
		}
	}
	hash, err := fileHash(filepath.Join(root, "binary"))
	if err != nil {
		return "", err
	}
	meta := updateSnapshot{ID: id, Component: component, Version: current, Target: target, SHA256: hash, Created: time.Now().Unix()}
	if err = writeUpdateJSON(filepath.Join(root, "manifest.json"), meta); err != nil {
		return "", err
	}
	if err = syncUpdateTree(root); err != nil {
		return "", err
	}
	ok = true
	return root, nil
}
