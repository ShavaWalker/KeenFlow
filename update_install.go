package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

var updateID = backupID
var panelInitName = regexp.MustCompile(`^S[0-9]+keenflow[a-zA-Z0-9_-]*$`)
var panelBinLine = regexp.MustCompile("(?m)^[ \\t]*bin=[\"']?([^\\s\"'\r\n#]+)")

type updateSnapshot struct {
	ID        string `json:"id"`
	Component string `json:"component"`
	Version   string `json:"version"`
	Target    string `json:"target"`
	SHA256    string `json:"sha256"`
	Created   int64  `json:"created"`
}
type updateJob struct {
	ID        string `json:"id"`
	Component string `json:"component"`
	Version   string `json:"version"`
	Phase     string `json:"phase"`
	Stage     string `json:"stage"`
	Message   string `json:"message"`
	Updated   int64  `json:"updated"`
	Busy      bool   `json:"busy"`
}
type updatePlan struct {
	ID, Component, Version, Current, Target, Init, Listen, BackupHash, CandidateHash, Active string
	Migrate                                                                                  bool
	Changes                                                                                  []updateChange
}

func writeUpdateJSON(path string, value any) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return atomic(path, b, 0600)
}
func readUpdateJSON(path string, value any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(value)
}
func jobBusy(phase string) bool {
	return phase == "preparing" || phase == "downloading" || phase == "validating" || phase == "backup" || phase == "installing" || phase == "recovering"
}
func (p *panel) updateJobStatus() updateJob {
	var j updateJob
	if !p.demo && !p.trial {
		_ = readUpdateJSON(filepath.Join(p.data, "update-job.json"), &j)
	}
	j.Busy = jobBusy(j.Phase)
	if !j.Busy && j.ID != "" && coreName(j.Component) != "" && p.cores != nil {
		p.mu.Lock()
		refresh := p.updateSeen != j.ID
		if refresh {
			p.updateSeen = j.ID
		}
		p.mu.Unlock()
		if refresh {
			arg := "version"
			if j.Component == "mihomo" {
				arg = "-v"
			}
			if out, err := p.run(4, j.Component, arg); err == nil {
				if v := strings.TrimPrefix(version.FindString(out), "v"); v != "" {
					p.mu.Lock()
					p.cores[j.Component] = v
					p.mu.Unlock()
				}
			}
		}
	}
	return j
}
func (p *panel) writeJob(j updateJob, phase, message string) error {
	j.Phase, j.Message, j.Updated = phase, message, time.Now().Unix()
	if phase != "failed" && phase != "done" && phase != "rolledBack" {
		j.Stage = phase
	}
	j.Busy = jobBusy(phase)
	return writeUpdateJSON(filepath.Join(p.data, "update-job.json"), j)
}
func (p *panel) xkeenInit() string {
	files, _ := os.ReadDir(filepath.Join(p.base, "etc/init.d"))
	for _, f := range files {
		if initName.MatchString(f.Name()) {
			return filepath.Join(p.base, "etc/init.d", f.Name())
		}
	}
	return ""
}
func resolved(path string) string {
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	p, err = filepath.Abs(p)
	if err != nil {
		return ""
	}
	return p
}
func (p *panel) panelInit(target string) (string, error) {
	dir := filepath.Join(p.base, "etc/init.d")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	found := ""
	for _, entry := range entries {
		if !panelInitName.MatchString(entry.Name()) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		b, err := os.ReadFile(path)
		if err != nil || len(b) > 1<<20 {
			continue
		}
		m := panelBinLine.FindSubmatch(b)
		if len(m) == 2 && resolved(string(m[1])) == target {
			if found != "" {
				return "", errors.New("Найдено несколько служб этой панели")
			}
			found = path
		}
	}
	if found == "" {
		return "", errors.New("Не найдена служба автозапуска именно этой панели")
	}
	if err := secureUpdateFile(found, false); err != nil {
		return "", err
	}
	return found, nil
}
func (p *panel) updateTarget(component string) (string, string, error) {
	var target string
	switch component {
	case "panel":
		exe, err := os.Executable()
		if err != nil {
			return "", "", err
		}
		target = resolved(exe)
	case "xray", "mihomo":
		target = resolved(p.program(component))
	default:
		return "", "", errors.New("Неизвестный компонент")
	}
	if target == "" {
		return "", "", errors.New("Исполняемый файл не найден")
	}
	if filepath.Dir(target) != filepath.Join(p.base, "sbin") && filepath.Dir(target) != filepath.Join(p.base, "bin") {
		return "", "", errors.New("Исполняемый файл находится вне каталогов Entware")
	}
	if err := secureUpdateFile(target, true); err != nil {
		return "", "", err
	}
	if component == "panel" {
		init, err := p.panelInit(target)
		return target, init, err
	}
	return target, "", nil
}
func (p *panel) updateBackups() []updateSnapshot {
	result := []updateSnapshot{}
	entries, _ := os.ReadDir(filepath.Join(p.data, "update-backups"))
	for _, e := range entries {
		if !e.IsDir() || !updateID.MatchString(e.Name()) {
			continue
		}
		var m updateSnapshot
		if readUpdateJSON(filepath.Join(p.data, "update-backups", e.Name(), "manifest.json"), &m) == nil &&
			m.ID == e.Name() && updateRepos[m.Component] != "" {
			result = append(result, m)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Created > result[j].Created })
	return result
}
func (p *panel) startUpdate(q request, restore bool) (any, error) {
	if p.demo || p.trial || runtime.GOOS != "linux" {
		return nil, errors.New("Установка доступна только на роутере")
	}
	if updateRepos[q.Core] == "" {
		return nil, errors.New("Неизвестный компонент")
	}
	if q.Action != "" && (q.Action != "migrate" || q.Core != "xray" || restore) {
		return nil, errors.New("Недопустимый режим обновления")
	}
	if !p.ops.TryLock() {
		return nil, errors.New("Дождитесь завершения текущей операции")
	}
	defer p.ops.Unlock()
	lock, err := lockUpdate(filepath.Join(p.data, "update.lock"))
	if err != nil {
		return nil, errors.New("Уже выполняется обновление")
	}
	handed := false
	defer func() {
		if !handed {
			lock.Close()
		}
	}()
	if p.updateJobStatus().Busy {
		return nil, errors.New("Сначала завершите предыдущее обновление")
	}
	if _, err := os.Stat(p.marker()); !os.IsNotExist(err) {
		return nil, errors.New("Сначала завершите восстановление ядра")
	}
	target, init, err := p.updateTarget(q.Core)
	if err != nil {
		return nil, err
	}
	active := p.running()
	if active == "both" || (q.Core == "mihomo" && active == "mihomo") {
		return nil, errors.New("Остановите Mihomo или выберите Xray перед обновлением")
	}
	var asset releaseAsset
	var source, next string
	if restore {
		if !updateID.MatchString(q.ID) {
			return nil, errors.New("Некорректная копия")
		}
		root := filepath.Join(p.data, "update-backups", q.ID)
		var m updateSnapshot
		if readUpdateJSON(filepath.Join(root, "manifest.json"), &m) != nil || m.ID != q.ID ||
			m.Component != q.Core || m.Target != target || m.SHA256 == "" {
			return nil, errors.New("Копия не соответствует установленному компоненту")
		}
		source = filepath.Join(root, "binary")
		h, err := fileHash(source)
		if err != nil || h != m.SHA256 {
			return nil, errors.New("Контрольная сумма копии не совпала")
		}
		next = m.Version
	} else {
		r, err := p.releaseFor(q.Core)
		if err != nil {
			return nil, err
		}
		next = strings.TrimPrefix(r.Tag, "v")
		if q.ID != next || !newerVersion(next, p.installedVersion(q.Core)) {
			return nil, errors.New("Версия изменилась. Проверьте обновления снова")
		}
		float := ""
		if q.Core == "mihomo" {
			float = p.mipsFloat()
		}
		var ok bool
		asset, ok = assetFor(r, q.Core, runtime.GOARCH, float)
		if !ok {
			return nil, errors.New("Нет подходящего архива с контрольной суммой GitHub")
		}
	}
	current := p.installedVersion(q.Core)
	if _, ok := versionParts(current); !ok {
		return nil, errors.New("Не удалось определить установленную версию")
	}
	if q.Core == "xray" && active == "xray" {
		if err := p.coreReady("xray"); err != nil {
			return nil, fmt.Errorf("Перед обновлением Xray не прошёл проверку. %w", err)
		}
	}
	id := fmt.Sprintf("%019d-%s", time.Now().UnixNano(), random(6))
	phase := "downloading"
	message := "Скачиваем архив версии " + next
	if source != "" {
		phase, message = "validating", "Проверяем выбранную резервную копию"
	}
	j := updateJob{ID: id, Component: q.Core, Version: next, Phase: phase, Stage: phase, Busy: true, Message: message}
	if err := p.writeJob(j, j.Phase, j.Message); err != nil {
		return nil, err
	}
	plan := updatePlan{ID: id, Component: q.Core, Version: next, Current: current, Target: target, Init: init, Listen: p.listen, Active: active, Migrate: q.Action == "migrate"}
	handed = true
	go p.prepareUpdate(j, plan, asset, source, lock)
	return j, nil
}
func (p *panel) prepareUpdate(j updateJob, plan updatePlan, asset releaseAsset, source string, lock *os.File) {
	defer lock.Close()
	root := filepath.Join(p.data, "update-work", plan.ID)
	fail := func(err error) {
		_ = p.writeJob(j, "failed", "Установка не началась. "+err.Error())
		if updateID.MatchString(plan.ID) {
			_ = os.RemoveAll(root)
		}
	}
	if err := os.MkdirAll(filepath.Dir(root), 0700); err != nil {
		fail(err)
		return
	}
	if err := os.Mkdir(root, 0700); err != nil {
		fail(err)
		return
	}
	candidate := filepath.Join(root, "binary")
	if source != "" {
		if _, err := copyRegular(source, candidate, maxUpdateBinary, 0700); err != nil {
			fail(err)
			return
		}
	} else {
		archive := filepath.Join(root, "archive")
		if err := downloadAsset(asset, archive); err != nil {
			fail(err)
			return
		}
		if err := extractBinary(archive, candidate, plan.Component, runtime.GOARCH); err != nil {
			fail(err)
			return
		}
	}
	if err := p.writeJob(j, "validating", "Проверяем архитектуру и версию обновления"); err != nil {
		fail(err)
		return
	}
	if err := checkELF(candidate, runtime.GOARCH); err != nil {
		fail(err)
		return
	}
	configDir := ""
	if plan.Migrate {
		var err error
		plan.Changes, configDir, err = p.stageXrayMigration(root)
		if err != nil {
			fail(err)
			return
		}
		if _, err = p.run(35, "xray", "run", "-test", "-confdir", configDir); err != nil {
			fail(errors.New("Текущий Xray не принимает преобразованную конфигурацию"))
			return
		}
	}
	if plan.Component == "mihomo" {
		configDir = filepath.Join(root, "mihomo-check")
		if err := p.stageMihomoCheck(configDir); err != nil {
			fail(err)
			return
		}
	}
	if err := p.validateUpdateBinary(candidate, plan.Component, plan.Version, configDir); err != nil {
		if plan.Component == "xray" && !plan.Migrate {
			if legacy, _ := p.xrayMigrationInfo(); legacy {
				fail(errors.New("Новая версия не приняла конфигурацию. Повторите установку с преобразованием исходящих подключений"))
				return
			}
		}
		fail(err)
		return
	}
	if err := p.writeJob(j, "backup", "Создаём резервную копию установленной версии"); err != nil {
		fail(err)
		return
	}
	backup, err := p.snapshotUpdate(plan.ID, plan.Component, plan.Target, plan.Init, plan.Current)
	if err != nil {
		fail(fmt.Errorf("Резервная копия не создана. %w", err))
		return
	}
	plan.BackupHash, err = fileHash(filepath.Join(backup, "binary"))
	if err != nil {
		fail(err)
		return
	}
	plan.CandidateHash, err = fileHash(candidate)
	if err != nil {
		fail(err)
		return
	}
	if err = writeUpdateJSON(filepath.Join(p.data, "update-plan.json"), plan); err != nil {
		fail(err)
		return
	}
	if err = p.writeJob(j, "installing", "Копия сохранена. Подготавливаем установку и проверку запуска"); err != nil {
		fail(err)
		return
	}
	if err = launchUpdateHelper(p.data, lock, false); err != nil {
		fail(err)
		return
	}
}
func (p *panel) validateUpdateBinary(path, component, expected string, configDirs ...string) error {
	args := map[string][]string{"panel": {"-version"}, "xray": {"version"}, "mihomo": {"-v"}}[component]
	if len(args) == 0 {
		return errors.New("Неизвестный компонент")
	}
	run := func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.Env = append(os.Environ(), "XRAY_LOCATION_ASSET="+filepath.Join(p.base, "etc/xray/dat"))
		cmd.WaitDelay = time.Second
		var out limited
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		return out.buf.String(), err
	}
	out, err := run(args...)
	if err != nil || strings.TrimPrefix(version.FindString(out), "v") != strings.TrimPrefix(expected, "v") {
		return errors.New("Новый бинарник не запускается или сообщает другую версию")
	}
	switch component {
	case "xray":
		dir := p.dir("xray")
		if len(configDirs) > 0 && configDirs[0] != "" {
			dir = configDirs[0]
		}
		_, err = run("run", "-test", "-confdir", dir)
	case "mihomo":
		dir := p.dir("mihomo")
		if len(configDirs) > 0 && configDirs[0] != "" {
			dir = configDirs[0]
		}
		_, err = run("-t", "-d", dir, "-f", filepath.Join(dir, "config.yaml"))
	}
	if err != nil {
		return errors.New("Новая версия не принимает текущую конфигурацию")
	}
	return nil
}

// The lock is inherited by the detached helper so it survives a panel restart.
func launchUpdateHelper(data string, lock *os.File, recover bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{"-update-helper", data}
	if recover {
		args = append(args, "-recover-update")
	}
	cmd := exec.Command(exe, args...)
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer null.Close()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = null, null, null
	if err = detachUpdate(cmd, lock); err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
func replaceUpdateFile(src, dst string) error {
	info, err := os.Stat(dst)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("Целевой файл недоступен")
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".keenflow-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	n, err := io.Copy(tmp, io.LimitReader(in, maxUpdateBinary+1))
	if err != nil || n <= 0 || n > maxUpdateBinary {
		return errors.New("Не удалось скопировать бинарник")
	}
	if err = keepOwner(tmp, dst); err != nil {
		return err
	}
	if err = tmp.Chmod(info.Mode().Perm()); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), dst); err != nil {
		return err
	}
	if dir, e := os.Open(filepath.Dir(dst)); e == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}
func updateCommand(path, action string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, action)
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer null.Close()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = null, null, null
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("Служба не выполнила команду %s", action)
	}
	return nil
}
func localUpdateHealth(listen, expected string, legacy bool) bool {
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil || (!ip.IsLoopback() && !ip.IsPrivate()) {
		return false
	}
	if !ip.IsLoopback() {
		addrs, err := net.InterfaceAddrs()
		if err != nil {
			return false
		}
		local := false
		for _, addr := range addrs {
			if a, _, e := net.ParseCIDR(addr.String()); e == nil && a.Equal(ip) {
				local = true
				break
			}
		}
		if !local {
			return false
		}
	}
	scheme := "https"
	if ip.IsLoopback() {
		scheme = "http"
	}
	path := "/healthz"
	if legacy {
		path = "/"
	}
	// Only the router's own address is allowed. No credentials are sent.
	tr := &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Timeout: 2 * time.Second, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	until := time.Now().Add(25 * time.Second)
	for time.Now().Before(until) {
		resp, err := client.Get(scheme + "://" + listen + path)
		if err == nil {
			ok := resp.StatusCode == http.StatusOK
			if ok && !legacy {
				var v struct {
					Version string `json:"version"`
				}
				ok = json.NewDecoder(io.LimitReader(resp.Body, 1024)).Decode(&v) == nil && v.Version == expected
			}
			resp.Body.Close()
			if ok {
				return true
			}
		}
		time.Sleep(time.Second)
	}
	return false
}
func (p *panel) validatePlan(plan updatePlan) error {
	if !updateID.MatchString(plan.ID) || updateRepos[plan.Component] == "" ||
		!validDigest("sha256:"+plan.BackupHash) || !validDigest("sha256:"+plan.CandidateHash) {
		return errors.New("Некорректный план обновления")
	}
	if filepath.Dir(plan.Target) != filepath.Join(p.base, "sbin") && filepath.Dir(plan.Target) != filepath.Join(p.base, "bin") {
		return errors.New("Недопустимый путь бинарника")
	}
	if err := secureUpdateFile(plan.Target, true); err != nil {
		return err
	}
	if plan.Component == "panel" {
		init, err := p.panelInit(plan.Target)
		if err != nil || init != plan.Init {
			return errors.New("Служба панели изменилась")
		}
	} else if resolved(p.program(plan.Component)) != plan.Target {
		return errors.New("Путь ядра изменился")
	}
	var m updateSnapshot
	root := filepath.Join(p.data, "update-backups", plan.ID)
	if readUpdateJSON(filepath.Join(root, "manifest.json"), &m) != nil || m.ID != plan.ID ||
		m.Component != plan.Component || m.Target != plan.Target || m.SHA256 != plan.BackupHash {
		return errors.New("Резервная копия не соответствует плану")
	}
	h, err := fileHash(filepath.Join(root, "binary"))
	if err != nil || h != plan.BackupHash {
		return errors.New("Резервная копия повреждена")
	}
	if (plan.Migrate || len(plan.Changes) > 0) && (plan.Component != "xray" || !plan.Migrate) {
		return errors.New("Недопустимый план миграции")
	}
	seen := map[string]bool{}
	for _, c := range plan.Changes {
		if !allowed("xray", c.Name) || seen[c.Name] || !validDigest("sha256:"+c.Before) || !validDigest("sha256:"+c.After) {
			return errors.New("Некорректный файл миграции")
		}
		seen[c.Name] = true
		h, err := fileHash(filepath.Join(root, "config", "xray", c.Name))
		if err != nil || h != c.Before {
			return errors.New("Копия конфигурации повреждена")
		}
	}
	return nil
}
func (p *panel) installPlan(plan updatePlan) (bool, error) {
	j := p.updateJobStatus()
	progress := func(message string) error { return p.writeJob(j, "installing", message) }
	if _, err := os.Stat(p.marker()); !os.IsNotExist(err) {
		return false, errors.New("Началось переключение ядра")
	}
	if plan.Component != "panel" && p.running() != plan.Active {
		return false, errors.New("Состояние ядра изменилось")
	}
	h, err := fileHash(plan.Target)
	if err != nil || h != plan.BackupHash {
		return false, errors.New("Исходный бинарник изменился")
	}
	candidate := filepath.Join(p.data, "update-work", plan.ID, "binary")
	h, err = fileHash(candidate)
	if err != nil || h != plan.CandidateHash {
		return false, errors.New("Новый бинарник повреждён")
	}
	for _, c := range plan.Changes {
		path, err := p.filePath("xray", c.Name)
		if err != nil {
			return false, err
		}
		h, err := fileHash(path)
		if err != nil || h != c.Before {
			return false, errors.New("Конфигурация Xray изменилась")
		}
		h, err = fileHash(filepath.Join(p.data, "update-work", plan.ID, "config", c.Name))
		if err != nil || h != c.After {
			return false, errors.New("Преобразованная конфигурация повреждена")
		}
	}
	if plan.Component == "panel" {
		if err := progress("Останавливаем панель для замены её файла"); err != nil {
			return false, err
		}
		if err := updateCommand(plan.Init, "stop"); err != nil {
			return true, err
		}
	} else if plan.Active == plan.Component {
		if err := progress("Останавливаем ядро перед заменой его файла"); err != nil {
			return false, err
		}
		if err := p.coreReady(plan.Component); err != nil {
			return false, err
		}
		if err := p.control(false).command("stop"); err != nil {
			return true, err
		}
		if err := p.control(false).stable(""); err != nil {
			return true, err
		}
	}
	if err := progress("Устанавливаем проверенный бинарный файл"); err != nil {
		return true, err
	}
	for _, c := range plan.Changes {
		path, err := p.filePath("xray", c.Name)
		if err != nil {
			return true, err
		}
		if err = replaceUpdateFile(filepath.Join(p.data, "update-work", plan.ID, "config", c.Name), path); err != nil {
			return true, err
		}
	}
	if err := replaceUpdateFile(candidate, plan.Target); err != nil {
		return true, err
	}
	if plan.Component == "panel" {
		if err := progress("Запускаем новую версию панели и проверяем доступность"); err != nil {
			return true, err
		}
		if err := updateCommand(plan.Init, "start"); err != nil {
			return true, err
		}
		if !localUpdateHealth(plan.Listen, plan.Version, false) {
			return true, errors.New("Новая панель не ответила на проверку")
		}
	} else if plan.Active == plan.Component {
		if err := progress("Запускаем обновлённое ядро и проверяем работу"); err != nil {
			return true, err
		}
		d := p.control(false)
		if err := d.command("start"); err != nil {
			return true, err
		}
		if err := d.stable(plan.Component); err != nil {
			return true, err
		}
		if err := d.ready(plan.Component); err != nil {
			return true, err
		}
	}
	return true, nil
}
func (p *panel) rollbackPlan(plan updatePlan) error {
	h, err := fileHash(plan.Target)
	if err != nil {
		return err
	}
	if h != plan.BackupHash && h != plan.CandidateHash {
		return errors.New("Бинарник изменён вне KeenFlow. Требуется ручное восстановление")
	}
	changed := false
	for _, c := range plan.Changes {
		path, err := p.filePath("xray", c.Name)
		if err != nil {
			return err
		}
		actual, err := fileHash(path)
		if err != nil || (actual != c.Before && actual != c.After) {
			return errors.New("Конфигурация изменена вне KeenFlow. Требуется ручное восстановление")
		}
		changed = changed || actual != c.Before
	}
	if plan.Component == "xray" && plan.Active == "xray" && h == plan.BackupHash && !changed && p.coreReady("xray") == nil {
		return nil
	}
	if plan.Component != "panel" && plan.Active == plan.Component {
		selected, err := p.configuredCore()
		if err != nil || selected != plan.Component {
			return errors.New("Выбор ядра изменился. Автовозврат остановлен")
		}
	}
	if plan.Component == "panel" {
		if err := updateCommand(plan.Init, "stop"); err != nil {
			return err
		}
	} else if plan.Active == plan.Component && p.running() != "" {
		if p.running() != plan.Component {
			return errors.New("Запущено другое ядро. Автовозврат остановлен")
		}
		if err := p.control(false).command("stop"); err != nil {
			return err
		}
		if err := p.control(false).stable(""); err != nil {
			return err
		}
	}
	for _, c := range plan.Changes {
		path, err := p.filePath("xray", c.Name)
		if err != nil {
			return err
		}
		if err = replaceUpdateFile(filepath.Join(p.data, "update-backups", plan.ID, "config", "xray", c.Name), path); err != nil {
			return err
		}
	}
	if h != plan.BackupHash {
		if err := replaceUpdateFile(filepath.Join(p.data, "update-backups", plan.ID, "binary"), plan.Target); err != nil {
			return err
		}
	}
	if plan.Component == "panel" {
		if err := updateCommand(plan.Init, "start"); err != nil {
			return err
		}
		if !localUpdateHealth(plan.Listen, plan.Current, true) {
			return errors.New("Предыдущая панель не ответила")
		}
	} else if plan.Active == plan.Component {
		d := p.control(false)
		if err := d.command("start"); err != nil {
			return err
		}
		if err := d.stable(plan.Component); err != nil {
			return err
		}
		if err := d.ready(plan.Component); err != nil {
			return err
		}
	}
	return nil
}
func runUpdateHelper(data string, recover bool) error {
	if err := inheritedUpdateLock(filepath.Join(data, "update.lock")); err != nil {
		return err
	}
	p := &panel{base: "/opt", data: data}
	var plan updatePlan
	j := p.updateJobStatus()
	cleanup := false
	defer func() {
		if cleanup && updateID.MatchString(j.ID) {
			_ = os.RemoveAll(filepath.Join(data, "update-work", j.ID))
		}
	}()
	if !j.Busy || readUpdateJSON(filepath.Join(data, "update-plan.json"), &plan) != nil || j.ID != plan.ID {
		return errors.New("Нет активного плана обновления")
	}
	if err := p.validatePlan(plan); err != nil {
		_ = p.writeJob(j, "failed", err.Error())
		return err
	}
	if !recover {
		time.Sleep(2 * time.Second)
		touched, err := p.installPlan(plan)
		if err == nil {
			err = p.writeJob(j, "done", "Обновление установлено. Резервная копия сохранена")
			cleanup = err == nil
			return err
		} else if !touched {
			err = p.writeJob(j, "failed", "Установка не началась. "+err.Error())
			cleanup = err == nil
			return err
		} else {
			_ = p.writeJob(j, "recovering", "Установка не прошла проверку. Возвращаем предыдущую версию")
		}
	}
	if err := p.rollbackPlan(plan); err != nil {
		_ = p.writeJob(j, "failed", "Не удалось завершить возврат. Резервная копия сохранена. "+err.Error())
		return err
	}
	err := p.writeJob(j, "rolledBack", "Установка не завершена. Предыдущая версия восстановлена")
	cleanup = err == nil
	return err
}
func (p *panel) watchUpdates() {
	if p.demo || p.trial {
		return
	}
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		j := p.updateJobStatus()
		if j.Busy {
			if lock, err := lockUpdate(filepath.Join(p.data, "update.lock")); err == nil {
				if j.Phase == "preparing" || j.Phase == "downloading" || j.Phase == "validating" || j.Phase == "backup" {
					_ = p.writeJob(j, "failed", "Подготовка была прервана. Установка не началась")
				} else {
					_ = launchUpdateHelper(p.data, lock, true)
				}
				lock.Close()
			}
		}
		<-t.C
	}
}
