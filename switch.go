package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// The watchdog and choice live on the router, independently of any HTTP
// connection. Only the previous and proposed core names go to disk.
type corePair struct{ From, To string }
type switchView struct {
	corePair
	ID, Phase, Message string
	Busy               bool
	Remaining          int
}
type coreSwitch struct {
	view   switchView
	until  time.Time
	decide chan string
}

const trialWindow = 90 * time.Second

func (s *coreSwitch) status() switchView {
	v := s.view
	if v.Phase == "trial" {
		v.Remaining = max(0, int((time.Until(s.until)+time.Second-1)/time.Second))
	}
	return v
}
func (p *panel) switchStatus() switchView {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.switches.status()
}
func (p *panel) marker() string { return filepath.Join(p.data, "pending-core.json") }
func (p *panel) checkpoint(pair corePair) error {
	payload, _ := json.Marshal(pair)
	if err := atomic(p.marker(), payload, 0600); err != nil {
		return errors.New("Не удалось записать данные для возврата. Проверьте место на накопителе Entware")
	}
	return nil
}
func (p *panel) newSwitch(pair corePair) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.switches = coreSwitch{view: switchView{corePair: pair, ID: random(15), Phase: "checking", Message: "Проверяем конфигурацию и возможность возврата", Busy: true}, decide: make(chan string, 1)}
}
func (p *panel) phase(phase, message string) {
	p.mu.Lock()
	v := &p.switches.view
	v.Phase = phase
	v.Message = message
	v.Busy = phase == "checking" || phase == "starting" || phase == "restoring" || phase == "trial"
	p.mu.Unlock()
	level := "info"
	switch phase {
	case "error", "retry":
		level = "error"
	case "restoring", "returned":
		level = "warn"
	case "done":
		level = "success"
	}
	p.add(level, "XKeen", message)
}
func (p *panel) beginSwitch(q request) (any, error) {
	if !p.ops.TryLock() {
		return nil, errors.New("Уже выполняется другая операция")
	}
	v, e := p.prepareSwitch(q)
	if e != nil {
		p.ops.Unlock()
		return nil, e
	}
	go func() {
		defer p.ops.Unlock()
		p.executeSwitch(p.control(q.Name == "simulate"), v.corePair, trialWindow)
	}()
	return v, nil
}
func (p *panel) prepareSwitch(q request) (switchView, error) {
	var empty switchView
	if _, e := os.Stat(p.marker()); !os.IsNotExist(e) {
		return empty, errors.New("Не завершён возврат ядра. Проверьте сообщение восстановления")
	}
	if coreName(q.Action) == "" || p.installedVersion(q.Action) == "" {
		return empty, errors.New("Ядро не установлено")
	}
	active := p.running()
	if active == "both" {
		return empty, errors.New("Обнаружены оба ядра. Уточните, какая служба управляет процессами")
	}
	if active != q.Source || active == q.Action {
		return empty, errors.New("Состояние изменилось. Обновите обзор и проверьте активное ядро")
	}
	pair := corePair{active, q.Action}
	p.newSwitch(pair)
	return p.switchStatus(), nil
}
func (p *panel) preflight(d coreDriver, pair corePair) error {
	selected, e := d.selected()
	if e != nil {
		return e
	}
	if pair.From != "" {
		if selected != pair.From {
			return errors.New("Ядро в автозапуске не совпадает с текущим процессом")
		}
		if e = d.validate(pair.From, false); e != nil {
			return fmt.Errorf("Нельзя гарантировать возврат. %w", e)
		}
	}
	if e = d.validate(pair.To, true); e != nil {
		return e
	}
	if d.probe != nil {
		if e = d.probe(pair.To); e != nil {
			return e
		}
	}
	check, e := d.selected()
	if e != nil || check != selected || d.active() != pair.From {
		return errors.New("Состояние XKeen изменилось во время проверки")
	}
	if pair.From != "" {
		return p.checkpoint(pair)
	}
	return nil
}
func (p *panel) executeSwitch(d coreDriver, pair corePair, window time.Duration) {
	if e := p.preflight(d, pair); e != nil {
		p.phase("error", "Переключение отменено до остановки службы. "+e.Error())
		return
	}
	p.phase("starting", "Выбираем "+coreName(pair.To)+" и проверяем запуск процесса")
	if e := d.activate(pair.To); e != nil {
		if pair.From == "" {
			p.phase("error", "До запуска не было активного ядра. "+e.Error())
			return
		}
		p.restoreCore(d, pair, e.Error())
		return
	}
	if pair.From == "" {
		p.phase("done", "Запущен процесс "+coreName(pair.To)+". Проверьте доступ к сайтам")
		return
	}
	p.mu.Lock()
	p.switches.until = time.Now().Add(window)
	deadline := p.switches.until
	decisions := p.switches.decide
	p.mu.Unlock()
	p.phase("trial", "Проверьте нужные сайты с устройства за роутером. Если связь работает, подтвердите выбор")
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	tick := time.NewTicker(max(d.interval, 100*time.Millisecond))
	defer tick.Stop()
	for {
		select {
		case choice := <-decisions:
			if choice != "keep" {
				p.restoreCore(d, pair, "Запрошен возврат")
				return
			}
			selected, e := d.selected()
			if e != nil || selected != pair.To || d.active() != pair.To || !time.Now().Before(deadline) {
				p.restoreCore(d, pair, "Не удалось подтвердить новое ядро вовремя")
				return
			}
			if d.ready != nil {
				if e = d.ready(pair.To); e != nil || !time.Now().Before(deadline) {
					p.restoreCore(d, pair, "Повторная проверка ядра не прошла")
					return
				}
			}
			if os.Remove(p.marker()) != nil {
				p.restoreCore(d, pair, "Не удалось сохранить подтверждение")
				return
			}
			p.phase("done", "Подтверждена работа "+coreName(pair.To))
			return
		case <-timer.C:
			p.restoreCore(d, pair, "Время подтверждения истекло")
			return
		case <-tick.C:
			if d.active() != pair.To {
				p.restoreCore(d, pair, "Процесс "+coreName(pair.To)+" остановился или появился второй процесс")
				return
			}
		}
	}
}
func (p *panel) restoreCore(d coreDriver, pair corePair, reason string) {
	old := coreName(pair.From)
	p.phase("restoring", reason+". Возвращаем "+old)
	if e := d.restore(pair.From); e != nil {
		p.phase("retry", reason+". Не удалось подтвердить возврат "+old+". "+e.Error())
		return
	}
	if err := os.Remove(p.marker()); err != nil && !os.IsNotExist(err) {
		p.phase("retry", old+" запущен. Не удалось завершить восстановление на диске")
		return
	}
	p.phase("returned", reason+". Снова запущен "+old+". Проверьте доступ к сайтам")
}
func (p *panel) switchDecision(q request) (any, error) {
	if q.Action == "retry" {
		if !p.ops.TryLock() {
			return nil, errors.New("Уже идёт возврат")
		}
		v := p.switchStatus()
		if v.Phase != "retry" || v.ID != q.ID {
			p.ops.Unlock()
			return nil, errors.New("Обновите состояние панели")
		}
		p.newSwitch(v.corePair)
		go func() {
			defer p.ops.Unlock()
			p.restoreCore(p.control(false), v.corePair, "Повторная попытка")
		}()
		return p.switchStatus(), nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	s := &p.switches
	if q.ID == "" || q.ID != s.view.ID || s.view.Phase != "trial" || !time.Now().Before(s.until) ||
		(q.Action != "keep" && q.Action != "back") {
		return nil, errors.New("Решение уже принято или время истекло. Обновите состояние")
	}
	s.view.Phase = "finishing"
	s.view.Message = "Проверяем решение"
	s.decide <- q.Action
	return s.status(), nil
}
func (p *panel) resumeSwitch() {
	b, e := os.ReadFile(p.marker())
	if os.IsNotExist(e) {
		return
	}
	var pair corePair
	if e != nil || json.Unmarshal(b, &pair) != nil || coreName(pair.From) == "" || coreName(pair.To) == "" {
		p.newSwitch(corePair{})
		p.phase("error", "Не удалось прочитать pending-core.json. Проверьте данные восстановления KeenFlow")
		return
	}
	p.ops.Lock()
	p.newSwitch(pair)
	go func() {
		defer p.ops.Unlock()
		p.restoreCore(p.control(false), pair, "Предыдущее переключение не подтверждено")
	}()
}
