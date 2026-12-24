'use strict'
const $ = (id) => document.getElementById(id)
const esc = (x) =>
  String(x ?? '').replace(
    /[<>"'&]/g,
    (c) => ({ '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;', '&': '&amp;' })[c],
  )
function icon(name, size = 18) {
  return `<svg aria-hidden="true" width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">${glyphs[name] || ''}</svg>`
}
const btn = (a, ic, text = '', css = '', attrs = '') =>
  `<button type="button" class="${css}" data-action="${a}" ${attrs}>${ic ? icon(ic, 17) : ''}${text}</button>`
const ib = (a, ic, label, attrs = '') =>
  btn(a, ic, '', 'icon', `title="${label}" aria-label="${label}" ${attrs}`)
const empty = (title, desc = '') =>
  `<div class="empty">${icon('folder-open', 32)}<strong>${esc(title)}</strong><span>${esc(desc)}</span></div>`
const names = { xray: 'Xray', mihomo: 'Mihomo', both: 'Xray + Mihomo' }
const navigation = [
  ['Мониторинг', ['overview', 'Обзор', 'layout-dashboard'], ['logs', 'Журналы', 'scroll-text']],
  [
    'Конфигурация',
    ['xray', 'Xray', 'box'],
    ['mihomo', 'Mihomo', 'cat'],
    ['rules', 'Маршрутизация', 'route'],
    ['nodes', 'Прокси-серверы', 'server'],
    ['subscriptions', 'Подписки', 'cloud-download'],
  ],
  ['Система', ['backups', 'Резервные копии', 'database-backup'], ['settings', 'Настройки', 'settings']],
]
const pages = Object.fromEntries(navigation.flatMap((g) => g.slice(1).map(([k, l]) => [k, l])))
let page = '',
  state = null,
  interval = Number(localStorage.interval || 3),
  period = '5',
  poll = null,
  locked = false,
  refreshing = false,
  renderID = 0,
  online = true,
  logged = false,
  updateState = null,
  updatePoll = null,
  updateCheckAt = 0,
  checkingUpdates = null
let source = 'panel',
  paused = false,
  level = '',
  query = '',
  records = [],
  lastToast = 0
let dark = localStorage.theme !== 'light'
function applyTheme() {
  document.documentElement.dataset.theme = dark ? 'dark' : 'light'
}
applyTheme()
async function api(op, data = {}) {
  const r = await fetch('/api/' + op, {
    method: 'POST',
    headers: { 'X-KeenFlow': '1', 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  })
  if (r.status === 401) {
    if (op !== 'login') login()
    throw Error(op === 'login' ? 'Проверьте пароль и повторите вход через секунду' : 'Войдите в панель')
  }
  if (!r.headers.get('Content-Type')?.includes('application/json')) throw Error('Сервер недоступен')
  const v = await r.json()
  if (!r.ok) throw Error(v.error || 'Ошибка запроса')
  return v
}
function toast(text, err = false) {
  clearTimeout(lastToast)
  $('notice').className = err ? 'error' : 'ok'
  $('notice').innerHTML =
    icon(err ? 'circle-alert' : 'circle-check', 20) + '<span>' + esc(text) + '</span>'
  $('notice').hidden = false
  lastToast = setTimeout(() => ($('notice').hidden = true), err ? 7000 : 3600)
}
const logo = '<div class="brand"><img src="/logo.svg" width="36" height="36" alt="">KeenFlow</div>'
function dialog(title, body, ok = '', onOK = null, danger = false) {
  const el = $('modal')
  el.onclose = () => {
    if (!el.open) el.replaceChildren()
  }
  el.innerHTML = `<form id="form"><div class="dialogHead"><h2>${esc(title)}</h2>${ib('close', 'x', 'Закрыть')}</div><div class="dialogBody">${body}<div id="dError" class="errtext"></div></div>
 <div class="actions end dialogFoot">${btn('close', '', ok ? 'Отмена' : 'Закрыть')}${ok ? `<button id="submit" class="${danger ? 'red' : 'primary'}">${ok}</button>` : ''}</div></form>`
  $('form').onsubmit = async (ev) => {
    ev.preventDefault()
    if (!onOK || locked) return
    $('submit').disabled = true
    locked = true
    $('dError').textContent = ''
    try {
      await onOK()
      el.close()
    } catch (e) {
      $('dError').textContent = e.message
    } finally {
      locked = false
      if ($('submit')) $('submit').disabled = false
    }
  }
  if (!el.open) el.showModal()
}
function login() {
  if (document.body.classList.contains('open')) setMenu(false, false)
  clearFeedSession()
  logged = false
  clearInterval(poll)
  clearInterval(updatePoll)
  updateState = null
  updateCheckAt = 0
  if ($('modal').open) $('modal').close()
  $('workspace').hidden = true
  if ($('auth')) return
  document.body.insertAdjacentHTML(
    'beforeend',
    `<div id="auth"><form class="card">${logo}<h1>Вход в панель</h1><label>Пароль администратора<input type="password" id="pwd" autocomplete="current-password" required></label><div class="errtext" id="loginerr"></div><button class="primary">Войти</button></form></div>`,
  )
  $('pwd').focus()
  $('auth').querySelector('form').onsubmit = async (ev) => {
    ev.preventDefault()
    try {
      await api('login', { password: $('pwd').value })
      $('auth').remove()
      await init()
    } catch (e) {
      if ($('loginerr')) $('loginerr').textContent = e.message
    }
  }
}
function format(n, d = 1) {
  return Number(n || 0).toLocaleString('ru-RU', { maximumFractionDigits: d })
}
const bytes = (n) =>
  n >= 1073741824
    ? format(n / 1073741824, 2) + ' ГБ'
    : n >= 1048576
      ? format(n / 1048576) + ' МБ'
      : format(n / 1024) + ' КБ'
const time = (t, seconds = true) =>
  new Date(t * 1000).toLocaleTimeString('ru-RU', {
    hour: '2-digit',
    minute: '2-digit',
    ...(seconds ? { second: '2-digit' } : {}),
  })
const date = (t) => new Date(t * 1000).toLocaleDateString('ru-RU') + ' · ' + time(t)
const upTime = (t) =>
  `${Math.floor(t / 86400)} д ${Math.floor((t % 86400) / 3600)} ч ${Math.floor((t % 3600) / 60)} мин`
const drawer = matchMedia('(max-width: 1100px)')
let railKey = '', barKey = ''
function setMenu(open, restoreFocus = true) {
  document.body.classList.toggle('open', open)
  document.querySelector('.shell').inert = open
  const menu = document.querySelector('#bar [data-action="menu"]')
  menu?.setAttribute('aria-expanded', String(drawer.matches ? open : !document.body.classList.contains('compact')))
  if (open) requestAnimationFrame(() => {
    if (document.body.classList.contains('open')) $('rail').querySelector('.nav.active')?.focus({ preventScroll: true })
  })
  else if (restoreFocus) menu?.focus({ preventScroll: true })
}
drawer.addEventListener('change', () => {
  if (document.body.classList.contains('open')) setMenu(false, false)
  document.body.classList.remove('compact')
  barKey = ''
  if (logged) chromeUI()
})
document.addEventListener('keydown', (e) => {
  if (!document.body.classList.contains('open')) return
  if (e.key === 'Escape') {
    e.preventDefault()
    setMenu(false)
  } else if (e.key === 'Tab') {
    const buttons = [...$('rail').querySelectorAll('button:not(:disabled)')]
    if (e.shiftKey && document.activeElement === buttons[0]) {
      e.preventDefault()
      buttons.at(-1)?.focus()
    } else if (!e.shiftKey && document.activeElement === buttons.at(-1)) {
      e.preventDefault()
      buttons[0]?.focus()
    }
  }
})
function chromeUI() {
  $('trialNotice').hidden = !state.trial
  const nextRailKey = JSON.stringify([page, state.active, state.demo])
  if (railKey !== nextRailKey) $('rail').innerHTML =
    logo +
    ib('menu', 'x', 'Закрыть меню', 'id="railClose"') +
    `<nav>${navigation.map(([g, ...items]) => `<div class="group"><div class="groupTitle">${g}</div>${items.map(([id, text, ic]) => `<button class="nav ${page === id ? 'active' : ''}" data-action="go:${id}" title="${text}">${icon(ic, 19)}<span>${text}</span>${state.active === id ? '<i class="dot live"></i>' : ''}</button>`).join('')}</div>`).join('')}</nav>
 <div class="railBottom"><div class="user"><span class="avatar">A</span><div><b>Администратор</b><small>KeenFlow v1.3.16</small></div>${state.demo ? '' : ib('logout', 'log-out', 'Выйти')}</div></div>`
  railKey = nextRailKey
  const nextBarKey = JSON.stringify([state.device, state.active, state.selected, state.cores, state.demo, state.trial, state.switch?.Busy, dark, updateState?.components?.some(c => c.available), drawer.matches, document.body.classList.contains('compact')])
  if (barKey !== nextBarKey) $('bar').innerHTML =
    `<div class="line">${ib('menu', 'panel-left', 'Меню', `aria-controls="rail" aria-expanded="${drawer.matches ? document.body.classList.contains('open') : !document.body.classList.contains('compact')}"`)}<span class="sep"></span>${icon('router', 19)}<strong>${esc(state.device)}</strong><span class="barUp">${icon('clock-3', 15)}<span id="uptime">${upTime(state.current.Uptime)}</span></span></div>
 <div class="line tools"><div class="barCoreArea">${topCoreUI()}${state.demo ? '<span class="demo" title="Тестовые данные. Роутер не подключён">' + icon('flask-conical', 14) + '<span class="demoFull">Демо-режим</span><span class="demoShort">Демо</span></span>' : ''}</div><span id="offline" hidden>Нет связи</span>${ib('refresh', 'refresh-cw', 'Обновить')}${btn('updates', 'bell', '', 'icon ' + (updateState?.components?.some(c => c.available) ? 'hasUpdate' : ''), 'title="Обновления" aria-label="Обновления"')}${ib('theme', dark ? 'sun' : 'moon', 'Сменить тему')}</div>`
  barKey = nextBarKey
  $('barCPU').textContent = format(state.current.CPU, 0) + '%'
  $('barRAM').textContent = format(state.current.RAM, 0) + '%'
  $('uptime').textContent = upTime(state.current.Uptime)
}
function topCoreUI() {
  const active = ['xray', 'mihomo'].includes(state.active) ? state.active : ''
  const target = active === 'xray' ? 'mihomo' : active === 'mihomo' ? 'xray' : ['xray', 'mihomo'].includes(state.selected) ? state.selected : 'xray'
  const locked = state.demo || state.trial || state.switch?.Busy || state.active === 'both' ? 'disabled' : ''
  const switchButton = state.cores[target] && state.active !== 'both' ? ib('service:' + target, active ? 'arrow-left-right' : 'play', active ? 'Сменить на ' + names[target] : 'Запустить ' + names[target], locked) : ''
  const serviceButtons = active
    ? ib('service:stop', 'square', 'Остановить ' + names[active], locked) + ib('service:restart', 'rotate-cw', 'Перезапустить ' + names[active], locked)
    : ib('service:start', 'play', 'Запустить XKeen', locked)
  return `<div class="barMetrics"><span class="barStat" title="Загрузка процессора"><b>CPU</b> <span id="barCPU"></span></span><span class="barStat" title="Использование памяти"><b>RAM</b> <span id="barRAM"></span></span><span class="barCore ${active || 'stopped'}"><i class="dot"></i>${active ? names[active] : state.active === 'both' ? 'Оба ядра' : 'Остановлено'}</span></div><div class="barServiceActions">${switchButton}${serviceButtons}</div>`
}
function head(title, actions = '', extra = '') {
  return `<div class="pageHead"><div class="line"><h1>${title}</h1>${extra}</div><div class="actions">${actions}</div></div>`
}
function overview() {
  let running = !!state.active
  const target = state.active === 'xray' ? 'mihomo' : state.active === 'mihomo' ? 'xray' : state.selected === 'xray' ? 'mihomo' : 'xray'
  const disabled =
    state.trial || state.switch?.Busy || state.switch?.Phase === 'retry' || state.active === 'both'
      ? 'disabled'
      : state.service
        ? ''
        : 'disabled title="XKeen не найден"'
  const acts =
    (running ? btn('service:stop', 'square', 'Остановить', '', disabled) : '') +
    btn(
      running ? 'service:restart' : 'service:start',
      running ? 'rotate-cw' : 'play',
      running ? 'Перезапустить' : 'Запустить',
      'primary',
      disabled,
    )
  const quickSwitch =
    state.cores[target] && !state.trial && state.active !== 'both'
      ? btn('service:' + target, 'arrow-left-right', 'Сменить на ' + names[target], 'link')
      : ''
  const status = `<span class="badge ${running ? 'green' : 'muted'}"><i class="dot"></i>XKeen ${running ? 'запущен' : 'остановлен'}</span>`
  return (
    head('Обзор системы', state.trial ? '' : acts + quickSwitch, status) +
    `<section class="metrics" id="metrics"></section>
 <div class="grid"><section class="card graph">
 <div class="between"><h2>Трафик сети</h2><div class="seg">${[
   ['5', '5 мин'],
   ['15', '15 мин'],
   ['60', '1 час'],
 ]
   .map(([n, l]) => btn('period:' + n, '', l, period === n ? 'chosen' : ''))
   .join('')}</div></div>
 <div class="legend"><span><i class="dot blue"></i>Приём</span><span><i class="dot purple"></i>Передача</span><small>${esc(state.iface)} · Мбит/с</small></div>
 <div id="chart"></div></section>
 <section class="card engines"><div class="between"><h2>Ядра прокси</h2><div class="actions">${btn('dnsDiag', 'shield-check', 'Проверить DNS', 'link')}${btn('diagnose', 'activity', 'Проверить', 'link', 'title="Диагностика без остановки службы"')}</div></div>
 ${['xray', 'mihomo']
   .map((c) => {
     const active = state.active === c || state.active === 'both',
       v = state.cores[c]
     return `<div class="engine ${active ? 'current' : ''}"><div class="coreLogo ${c}">${c === 'xray' ? '<svg width="26" height="26" viewBox="0 0 28 28" fill="currentColor"><path d="M1 3h7l17 22h-7zM18 3h7l-8 10-3-4zM1 25l9-11 3 4-5 7z"/></svg>' : icon('cat', 25)}</div><div class="engineText"><b>${names[c]}</b><small>${v ? state.trial ? 'Установлено' : 'v' + esc(v) : 'Не установлено'}</small></div>${ib('go:' + c, 'file-code-2', 'Открыть редактор')}${active ? '<span class="liveText"><i class="dot"></i>Активно</span>' : v && !state.trial ? btn('service:' + c, running ? 'arrow-left-right' : 'play', running ? 'Переключить' : 'Запустить', 'small', disabled) : ''}</div>`
   })
   .join('')}
 <div class="stats"><div><span>Получено</span><strong>${icon('arrow-down', 15)}<b id="received"></b></strong></div><div><span>Отправлено</span><strong>${icon('arrow-up', 15)}<b id="sent"></b></strong></div></div>
 </section></div>
 <section class="card events"><div class="between"><h2>Последние события</h2>${btn('go:logs', '', 'Весь журнал ' + icon('arrow-right', 16), 'link')}</div><div id="recent"></div></section>`
  )
}
function curve(points) {
  if (!points.length) return ''
  let path = `M${points[0][0]},${points[0][1]}`
  for (let i = 1; i < points.length; i++) {
    const [a, b] = points[i - 1],
      [x, y] = points[i],
      mid = (x + a) / 2
    path += ` C${mid},${b} ${mid},${y} ${x},${y}`
  }
  return path
}
function series(id, pts, base, c, sw) {
  const path = curve(pts)
  return `<defs><linearGradient id="${id}" x1="0" x2="0" y1="0" y2="1"><stop offset="0%" stop-color="${c}" stop-opacity=".29"/><stop offset="100%" stop-color="${c}" stop-opacity=".01"/></linearGradient></defs>
 <path d="${path} L${pts.at(-1)[0]},${base} L${pts[0][0]},${base} Z" fill="url(#${id})"/>
 <path d="${path}" stroke="${c}" stroke-width="${sw}" stroke-linecap="round" fill="none" vector-effect="non-scaling-stroke"/>`
}
function spark(i, color) {
  const vals = state.history.slice(-28).map((row) => row[i])
  if (vals.length < 2) return ''
  let lo = Math.min(...vals),
    scale = Math.max(0.1, Math.max(...vals) - lo)
  return `<svg viewBox="0 0 100 44" preserveAspectRatio="none" class="spark">${series(
    's' + i,
    vals.map((v, j) => [(j * 100) / (vals.length - 1), 36 - ((v - lo) * 29) / scale]),
    44,
    color,
    1.65,
  )}</svg>`
}
function drawGraph() {
  const plot = $('chart'),
    h = state.history
  if (!plot || !h.length) return
  const w = plot.clientWidth,
    height = plot.clientHeight
  if (!w || !height) return
  let peak = Math.max(1, ...h.flatMap((v) => [v[1], v[2]]))
  let step =
    [0.25, 0.5, 1, 2, 5, 10, 20, 25, 40, 50, 100, 200, 250, 500, 1000, 2500, 5000].find(
      (x) => x * 4 >= peak,
    ) || Math.ceil(peak / 4)
  const left = 34,
    right = 7,
    top = 10,
    base = height - 26,
    ww = w - left - right
  const x = (i) => left + (ww * i) / Math.max(1, h.length - 1),
    y = (v) => base - ((base - top) * v) / (4 * step)
  let lines = '',
    ticks = Math.min(h.length - 1, w > 550 ? 5 : w > 350 ? 4 : 3)
  for (let j = 0; j <= 4; j++) {
    const yy = y(step * j)
    lines += `<path d="M${left} ${yy}h${ww}" stroke="var(--line)" stroke-dasharray="4 4"/><text x="0" y="${yy + 4}">${format(step * j, 2)}</text>`
  }
  for (let j = 0; j <= ticks; j++) {
    let idx = Math.round((j / ticks) * (h.length - 1))
    lines += `<text x="${left + (j / ticks) * ww}" y="${height - 2}" text-anchor="${!j ? 'start' : j === ticks ? 'end' : 'middle'}">${time(h[idx][0], h.at(-1)[0] - h[0][0] < ticks * 60 - 5)}</text>`
  }
  plot.innerHTML =
    h.length < 2
      ? empty('Собираем данные', 'Первое измерение появится через несколько секунд')
      : `<svg width="${w}" height="${height}">${lines}${[1, 2]
          .map((i) =>
            series(
              'area' + i,
              h.map((r, j) => [x(j), y(r[i])]),
              base,
              i === 1 ? 'var(--blue)' : 'var(--purple)',
              2.25,
            ),
          )
          .join('')}<g id="guide"></g></svg><div id="tooltip" hidden></div>`
  plot.onpointermove = (e) => {
    if (!$('guide')) return
    const idx = Math.min(
      h.length - 1,
      Math.max(
        0,
        Math.round(((e.clientX - plot.getBoundingClientRect().left - left) / ww) * (h.length - 1)),
      ),
    )
    const row = h[idx],
      xx = x(idx)
    $('guide').innerHTML =
      `<path d="M${xx} ${top}V${base}" stroke="var(--muted)" stroke-dasharray="3 4"/>` +
      [1, 2]
        .map(
          (i) =>
            `<circle cx="${xx}" cy="${y(row[i])}" r="4" fill="var(--${i === 1 ? 'blue' : 'purple'})" stroke="var(--text)" stroke-width="1.5"/>`,
        )
        .join('')
    let t = $('tooltip')
    t.hidden = false
    t.style.left = Math.max(0, xx > w - 170 ? xx - 160 : xx + 10) + 'px'
    t.innerHTML = `<b>${time(row[0])}</b><br>Приём · ${format(row[1], 2)}<br>Передача · ${format(row[2], 2)}`
  }
  plot.onpointerleave = () => {
    if ($('guide')) {
      $('guide').innerHTML = ''
      $('tooltip').hidden = true
    }
  }
}
function updateOverview() {
  if (!$('metrics')) return
  const s = state.current
  $('metrics').innerHTML = [
    ['Приём', 'arrow-down-left', 'blue', format(s.Down, s.Down > 99 ? 1 : 2), 'Мбит/с'],
    ['Передача', 'arrow-up-right', 'purple', format(s.Up, s.Up > 99 ? 1 : 2), 'Мбит/с'],
    ['Процессор', 'cpu', 'teal', format(s.CPU, 0), '%'],
    ['Память', 'memory-stick', 'orange', format(s.RAM, 0), '%'],
  ]
    .map(
      ([label, ic, c, n, u], i) =>
        `<article class="card metric" title="${i === 3 ? bytes(s.Used) + ' / ' + bytes(s.Total) : label}"><div class="metricName"><div class="tint ${c}">${icon(ic, 18)}</div>${label}</div><div class="metricBottom"><div class="metricNo">${n}<small>${u}</small></div>${spark(i + 1, 'var(--' + c + ')')}</div></article>`,
    )
    .join('')
  $('received').textContent = bytes(s.Received)
  $('sent').textContent = bytes(s.Sent)
  $('recent').innerHTML = logTable(state.events)
  if (!$('tooltip') || $('tooltip').hidden) drawGraph()
}
async function dnsDiag() {
  const r = await api('dnsDiagnostics')
  const checks = (r.checks || []).map((c) => `<tr><td><b>${esc(c.server)}</b></td><td class="${c.udp ? 'good' : 'bad'}">${c.udp ? 'OK · ' + esc(c.udpMs) + ' мс' : 'Нет ответа'}</td><td class="${c.tcp ? 'good' : 'bad'}">${c.tcp ? 'OK · ' + esc(c.tcpMs) + ' мс' : 'Нет ответа'}</td></tr>`).join('')
  const listener = (r.listeners || []).map((x) => `<li>${esc(x)}</li>`).join('') || '<li>Локальный слушатель порта 53 найден</li>'
  const body = `<div class="dnsDiag ${r.status === 'ok' ? 'ok' : 'warn'}"><p><b>${r.status === 'ok' ? 'DNS работает' : 'Нужна проверка DNS'}</b></p><p class="hint">${esc(r.hint || 'Ответы получены от настроенных серверов.')}</p><p class="hint">Это аварийная проверка: панель только читает состояние и ничего не меняет.</p><h3>Настроенные nameserver</h3><p>${(r.config || []).map(esc).join(', ') || 'Не найдены'}</p><h3>Порт 53</h3><ul>${listener}</ul><table class="dnsTable"><thead><tr><th>Сервер</th><th>UDP</th><th>TCP</th></tr></thead><tbody>${checks || '<tr><td colspan="3">Проверки не выполнены</td></tr>'}</tbody></table></div>`
  dialog('Проверка DNS · аварийная диагностика', body)
}
async function mihomoLive() {
  const r = await api('mihomoLive')
  if (!r.available) {
    dialog('Живые подключения Mihomo', `<div class="mihomoLive empty">${icon('activity', 32)}<strong>Clash API недоступен</strong><span>${esc(r.error || 'Включите external-controller в config.yaml и запустите Mihomo.')}</span></div>`)
    return
  }
  const rows = (r.connections || []).map((c) => {
    const m = c.metadata || {}, chain = Array.isArray(c.chains) ? c.chains.join(' → ') : '—'
    const target = [m.host || m.destinationIP, m.destinationPort].filter(Boolean).join(':')
    return `<tr><td>${esc(m.sourceIP || '—')}</td><td><b>${esc(target || '—')}</b><small>${esc(m.network || '')}</small></td><td>${esc(chain)}</td><td>${esc(c.rule || '—')}</td><td>${format(c.download || 0)} / ${format(c.upload || 0)}</td></tr>`
  }).join('')
  dialog('Живые подключения Mihomo', `<p class="hint">Clash API · ${esc(r.endpoint)} · ${esc(r.connectionCount || 0)} подключений · ${esc(r.proxyCount || 0)} прокси</p><table class="dnsTable mihomoTable"><thead><tr><th>Источник</th><th>Назначение</th><th>Цепочка</th><th>Правило</th><th>↓ / ↑</th></tr></thead><tbody>${rows || '<tr><td colspan="5">Активных подключений нет</td></tr>'}</tbody></table>`)
}
function showDiff() {
  const before = saved.split(/\r?\n/), after = draft.split(/\r?\n/), oldRows = [], newRows = []
  const max = Math.max(before.length, after.length)
  let changed = false
  for (let i = 0; i < max; i++) {
    const same = before[i] === after[i]
    const oldClass = same ? 'diffSame' : before[i] === undefined ? 'diffEmpty' : 'diffDel'
    const newClass = same ? 'diffSame' : after[i] === undefined ? 'diffEmpty' : 'diffAdd'
    if (!same) changed = true
    oldRows.push(`<div class="diffLine ${oldClass}"><span class="diffNo">${before[i] === undefined ? '' : i + 1}</span><code>${before[i] === undefined ? '&nbsp;' : esc(before[i])}</code></div>`)
    newRows.push(`<div class="diffLine ${newClass}"><span class="diffNo">${after[i] === undefined ? '' : i + 1}</span><code>${after[i] === undefined ? '&nbsp;' : esc(after[i])}</code></div>`)
    if (oldRows.length >= 800) {
      oldRows.push('<div class="diffLine diffEmpty"><span class="diffNo">…</span><code>Сравнение ограничено 800 строками</code></div>')
      newRows.push('<div class="diffLine diffEmpty"><span class="diffNo">…</span><code>Сравнение ограничено 800 строками</code></div>')
      break
    }
  }
  const panes = `<div class="diffColumns"><section><h3>Сохранённый файл</h3><div class="diffPane">${oldRows.join('')}</div></section><section><h3>Черновик</h3><div class="diffPane">${newRows.join('')}</div></section></div>`
  dialog('Сравнение с сохранённым файлом', `<p class="hint">Красное — удалено, зелёное — добавлено. Слева сохранённая версия, справа черновик. Сравнение ничего не записывает.</p>${changed ? panes : '<div class="diffEmptyState">Изменений нет</div>'}`)
}
window.addEventListener('resize', drawGraph)
function logTable(list) {
  const labels = { success: 'Успех', info: 'Инфо', debug: 'Отладка', trace: 'Трассировка', warn: 'Внимание', error: 'Ошибка', fatal: 'Критично' }
  return list.length
    ? list
        .map(
          (r) =>
            `<div class="logRow"><time title="${r.T ? date(r.T) : ''}">${r.T ? time(r.T) : '—'}</time><div><span class="level ${r.Level}">${labels[r.Level] || esc(r.Level)}</span></div><strong>${esc(r.Source)}</strong><span>${esc(r.Message)}</span></div>`,
        )
        .join('')
    : empty('Событий нет')
}
async function logSettings() {
  const core = source === 'mihomo' ? 'mihomo' : source === 'access' || source === 'error' ? 'xray' : ''
  if (!core) throw Error('Выберите журнал Xray или Mihomo')
  const cfg = await api('logConfig', { source: core })
  const levels = core === 'xray'
    ? [['none', 'Выключено'], ['error', 'Только ошибки'], ['warning', 'Предупреждения'], ['info', 'Информация'], ['debug', 'Отладка']]
    : [['silent', 'Выключено'], ['error', 'Только ошибки'], ['warn', 'Предупреждения'], ['info', 'Информация'], ['debug', 'Отладка']]
  dialog(
    'Настройка записи · ' + names[core],
    `<label>Уровень<select id="logLevelSet">${levels.map(([v, l]) => `<option value="${v}" ${v === cfg.level ? 'selected' : ''}>${l}</option>`).join('')}</select></label><label class="checkRow logCheck"><input type="checkbox" id="logEnabled" ${cfg.enabled ? 'checked' : ''}>Записывать журнал на роутер</label><p class="hint">Панель читает последние строки в реальном времени. После сохранения перезапустите ${names[core]}, чтобы новое логирование вступило в силу.</p>`,
    'Сохранить настройки',
    async () => {
      const r = await api('logControl', { source: core, level: $('logLevelSet').value, action: $('logEnabled').checked ? 'enable' : 'disable' })
      toast(r.message)
      await loadLog()
    },
  )
}
function logsView() {
  const sources = {
    panel: 'События панели',
    access: 'Xray · доступ',
    error: 'Xray · ошибки',
    mihomo: 'Mihomo',
    xkeen: 'XKeen',
  }
  return (
    head(
      'Журналы',
      btn('pause', paused ? 'play' : 'pause', paused ? 'Продолжить' : 'Живой просмотр', 'small ' + (paused ? '' : 'primary')) +
        btn('logSettings', 'sliders-horizontal', 'Настройка записи', 'small', ['access', 'error', 'mihomo'].includes(source) ? '' : 'disabled title="Выберите журнал Xray или Mihomo"') +
        btn('exportLogs', 'download', 'Скачать', 'small'),
    ) +
    `<section class="card"><div class="logToolbar"><span class="${paused ? 'logPaused' : 'logLive'}">${icon(paused ? 'pause' : 'radio', 15)}${paused ? 'Просмотр приостановлен' : 'LIVE · обновление каждую секунду'}</span><small>Показываются строки всех уровней</small></div><div class="filter"><select id="source" aria-label="Источник">${Object.entries(
      sources,
    )
      .map(([s, l]) => `<option value="${s}" ${source === s ? 'selected' : ''}>${l}</option>`)
      .join(
        '',
      )}</select><label class="search">${icon('search')}<input id="query" placeholder="Поиск по журналу" value="${esc(query)}"></label><select id="level" aria-label="Уровень"><option value="">Все уровни</option><option value="trace">Трассировка</option><option value="debug">Отладка</option><option value="info">Инфо</option><option value="success">Успех</option><option value="warn">Внимание</option><option value="error">Ошибка</option><option value="fatal">Критично</option></select></div><div id="records"></div></section>`
  )
}
function filtered() {
  return records.filter(
    (r) =>
      (!level || level === r.Level) &&
      (r.Message + ' ' + r.Source).toLowerCase().includes(query.toLowerCase()),
  )
}
function displayLog() {
  if ($('records')) $('records').innerHTML = logTable(filtered())
}
async function loadLog() {
  const src = source
  try {
    const rows = await api('logs', { source: src })
    if (source === src) {
      records = rows
      displayLog()
    }
  } catch (e) {
    if ($('records') && source === src) {
      records = []
      $('records').innerHTML = empty('Журнал недоступен', e.message)
    }
  }
}
function settings() {
  const s = state.current
  return (
    head('Настройки') +
    `${state.demo || state.trial ? '' : `<section class="card prefs"><h2>Безопасность</h2><p class="hint">Пароль администратора хранится на роутере только в виде SHA-256-хэша. Сессия входа действует 30 дней на этом устройстве.</p><div class="prefsActions">${btn('changePassword', 'key-round', 'Изменить пароль', 'primary')}</div></section>`}` +
    `<section class="card prefs"><h2>Интерфейс</h2>
 <div class="setting">Тема панели${btn('theme', dark ? 'moon' : 'sun', dark ? 'Тёмная' : 'Светлая')}</div>
 <div class="setting">Обновлять данные<select id="interval" aria-label="Интервал">${[3, 5, 10, 30].map((i) => `<option ${i === interval ? 'selected' : ''} value="${i}">Каждые ${i} с</option>`).join('')}</select></div>
 <div class="setting">Режим работы<b>${state.trial ? 'Пробный · временные копии' : state.demo ? 'Демонстрационный' : 'Keenetic · Entware'}</b></div></section>
 <section class="card prefs"><h2>Обновления</h2><p class="hint">KeenFlow, Xray и Mihomo проверяются через GitHub. Перед установкой создаётся резервная копия.</p><div class="prefsActions">${btn('updates', 'bell', 'Проверить обновления', 'primary')}</div></section>
 <section class="card prefs"><h2>Система</h2>${[
   ['Устройство', state.device],
   ['Время работы', upTime(s.Uptime)],
   ['Оперативная память', bytes(s.Used) + ' из ' + bytes(s.Total)],
   ['Интерфейс сети', state.iface],
   ['Xray', '/opt/etc/xray/configs/'],
   ['Mihomo', '/opt/etc/mihomo/config.yaml'],
   ['Версия KeenFlow', '1.3.16'],
 ]
   .map(([k, v]) => `<div class="setting">${k}<b>${esc(v)}</b></div>`)
   .join('')}</section>`
  )
}
const updateNames = { panel: 'KeenFlow', xray: 'Xray', mihomo: 'Mihomo' }
async function checkUpdates(force = false) {
  if (!logged) return
  if (checkingUpdates) {
    await checkingUpdates
    if (!force || !logged) return
  }
  const pending = (async () => {
    updateState = await api('updateCheck', force ? { action: 'refresh' } : {})
    updateCheckAt = Date.now()
    if (logged) chromeUI()
  })()
  checkingUpdates = pending
  try {
    await pending
  } finally { if (checkingUpdates === pending) checkingUpdates = null }
}
async function updates() {
  if (updateState?.job?.busy) {
    updateProgressDialog(updateState.job)
    return
  }
  await checkUpdates(true)
  const r = updateState
  if (!r) return
  if (r.job?.busy) {
    updateProgressDialog(r.job)
    return
  }
  const copies = await api('updateBackups')
  const busy = r.job?.busy
  const rows = r.components.map(c => `<article class="updateItem">
    <div class="updateInfo"><strong>${esc(updateNames[c.component])}</strong><div class="hint">Установлено ${esc(c.current || '—')} · GitHub ${esc(c.latest || '—')}</div>
    <div class="updateMessage ${c.available ? 'available' : ''}">${esc(c.message || (c.available ? 'Доступно обновление' : 'Обновление не требуется'))}</div></div>
    <div class="updateActions"><a class="updateLink" href="${esc(c.url)}" target="_blank" rel="noreferrer">GitHub ${icon('external-link', 14)}</a>${c.canInstall && !busy ? btn('installUpdate:' + c.component, 'download', 'Установить', 'primary') : ''}</div></article>`).join('')
  const backups = copies.length ? copies.slice(0, 20).map(b => `<article class="updateItem"><div class="updateInfo"><strong>${esc(updateNames[b.component])} · ${esc(b.version)}</strong><div class="hint">${date(b.created)}</div></div>${!busy && !state.demo && !state.trial ? `<div class="updateActions">${btn('restoreUpdate:' + b.id + ':' + b.component, 'rotate-ccw', 'Вернуть')}</div>` : ''}</article>`).join('') : `<div class="updateEmpty">${icon('database-backup', 20)}<span>Копий обновлений пока нет.</span></div>`
  dialog('Обновления', `<div class="updatePanel"><div class="between"><p class="hint">Перед установкой сохраняются бинарник и конфигурации.</p>${btn('refreshUpdates', 'refresh-cw', 'Проверить заново', 'small')}</div>${r.job?.message ? `<p class="updateMessage">${esc(r.job.message)}</p>` : ''}<div class="updateList">${rows}</div><h3>Копии обновлений</h3><div class="updateList">${backups}</div></div>`)
}
function updateProgressMarkup(job) {
  const steps = [
    ['downloading', 'Загрузка'],
    ['validating', 'Проверка'],
    ['backup', 'Резервная копия'],
    ['installing', 'Установка и запуск'],
  ]
  const names = { panel: 'KeenFlow', xray: 'Xray', mihomo: 'Mihomo' }
  const active = job.stage || job.phase
  const current = active === 'recovering' ? 3 : Math.max(0, steps.findIndex(([stage]) => stage === active))
  const complete = job.phase === 'done'
  const failed = ['failed', 'rolledBack'].includes(job.phase)
  const heading = complete ? 'Обновление установлено' : job.phase === 'rolledBack'
    ? 'Предыдущая версия восстановлена' : job.phase === 'failed' ? 'Не удалось установить обновление'
      : job.phase === 'recovering' ? 'Возвращаем предыдущую версию' : `Установка ${names[job.component] || 'обновления'} ${job.version || ''}`
  const items = steps.map(([stage, label], index) => {
    const state = complete || (current > 0 && index < current) ? 'complete' : index === current
      ? failed ? 'failed' : 'active' : 'pending'
    const marker = state === 'complete' ? '✓' : state === 'active' ? '<span class="updateStepPulse"></span>' : String(index + 1)
    return `<li class="updateStep ${state}" ${state === 'active' ? 'aria-current="step"' : ''}><span class="updateStepMarker">${marker}</span><span>${label}</span></li>`
  }).join('')
  const key = [job.phase, job.stage, job.message].join(':')
  return `<div class="updateProgressBody" data-update-key="${esc(key)}"><div class="updateProgressTitle"><strong>${esc(heading)}</strong><span>${complete ? 'Готово' : failed ? 'Завершено с возвратом' : `${Math.min(current + 1, steps.length)} из ${steps.length} этапов`}</span></div><ol class="updateSteps" aria-label="Этапы обновления">${items}</ol><p class="updateProgressMessage" role="status" aria-live="polite">${esc(job.message || '')}</p></div>`
}
function updateProgressDialog(job) {
  const modal = $('modal')
  const body = modal.querySelector('.updateProgressBody')
  const next = updateProgressMarkup(job)
  if (body && modal.open) {
    if (body.dataset.updateKey !== [job.phase, job.stage, job.message].join(':')) body.outerHTML = next
    return
  }
  const names = { panel: 'KeenFlow', xray: 'Xray', mihomo: 'Mihomo' }
  dialog(`Обновление · ${names[job.component] || 'KeenFlow'}`, next)
}
function confirmUpdate(component, id, restore = false) {
  const c = updateState?.components?.find(v => v.component === component)
  if (!c) return
  const version = restore ? 'из резервной копии' : c.latest
  const migration = !restore && component === 'xray' && c.migration
  dialog(`${restore ? 'Восстановить' : 'Установить'} ${updateNames[component]} ${version}?`,
    '<p>Сначала будет создана резервная копия текущего состояния. При ошибке панель попробует вернуть прежнюю версию. Обновление активного Xray кратковременно прервёт соединение.</p>' +
    (migration ? '<label><input id="migrateXray" type="checkbox"> Преобразовать старые исходящие подключения Xray</label><p class="hint">Преобразованная конфигурация проверяется обеими версиями Xray. Оригиналы сохраняются в копии.</p>' : ''),
    restore ? 'Восстановить' : 'Установить', async () => {
      const job = await api(restore ? 'updateRestore' : 'updateInstall', { core: component, id, action: migration && $('migrateXray').checked ? 'migrate' : '' })
      if (updateState) updateState.job = job
      setTimeout(() => updateProgressDialog(job), 0)
    })
}
function changePassword() {
  dialog(
    'Изменить пароль администратора',
    `<label>Новый пароль<input id="newPassword" type="password" minlength="8" maxlength="256" autocomplete="new-password" required></label><label>Повторите пароль<input id="confirmPassword" type="password" minlength="8" maxlength="256" autocomplete="new-password" required></label><p class="hint">Минимум 8 символов. После изменения текущий сеанс сохранится.</p>`,
    'Сохранить',
    async () => {
      const password = $('newPassword').value
      if (password !== $('confirmPassword').value) throw Error('Пароли не совпадают')
      const r = await api('changePassword', { newPassword: password })
      toast(r.message || 'Пароль изменён')
    },
  )
}
function download(name, text) {
  const a = document.createElement('a')
  a.href = URL.createObjectURL(new Blob([text], { type: 'text/plain;charset=utf-8' }))
  a.download = name
  a.click()
  setTimeout(() => URL.revokeObjectURL(a.href), 2000)
}
function service(action) {
  const title = { start: 'Запустить', stop: 'Остановить', restart: 'Перезапустить' }[action] + ' XKeen?'
  const body = state.demo
    ? 'В деморежиме изменится только состояние тестовой службы.'
    : `Панель выполнит <code>xkeen -${action}</code>. Соединение может прерваться.`
  dialog(
    title,
    body,
    'Подтвердить',
    async () => {
      const r = await api('service', { action })
      await refresh(true)
      toast(r.message)
      setTimeout(() => refresh(true), 3200)
      if (r.detail) setTimeout(() => dialog('Ответ XKeen', '<pre>' + esc(r.detail) + '</pre>'), 80)
    },
    action === 'stop',
  )
}
async function render(next) {
  const token = ++renderID
  page = next
  document.title = pages[page] + ' · KeenFlow'
  chromeUI()
  $('view').innerHTML = ''
  resetEdit()
  if (page === 'overview') {
    $('view').innerHTML = overview()
    updateOverview()
  } else if (page === 'settings') {
    $('view').innerHTML = settings()
    $('interval').onchange = (e) => {
      interval = Number(e.target.value)
      localStorage.interval = interval
      startPoll()
    }
  } else if (page === 'logs') {
    $('view').innerHTML = logsView()
    $('level').value = level
    $('source').onchange = (e) => {
      source = e.target.value
      const settingsButton = document.querySelector('[data-action="logSettings"]')
      const canConfigure = ['access', 'error', 'mihomo'].includes(source)
      if (settingsButton) {
        settingsButton.disabled = !canConfigure
        settingsButton.title = canConfigure ? '' : 'Выберите журнал Xray или Mihomo'
      }
      loadLog()
    }
    $('level').onchange = (e) => {
      level = e.target.value
      displayLog()
    }
    $('query').oninput = (e) => {
      query = e.target.value
      displayLog()
    }
    if (paused) displayLog()
    else await loadLog()
  } else await configView(token)
}
async function go(to) {
  const changeSource = canSwitchSource(to)
  if (!changeSource && !canLeave()) return
  if (!pages[to]) to = 'overview'
  const wasOpen = document.body.classList.contains('open')
  if (wasOpen) setMenu(false, false)
  if (location.hash !== '#' + to) history.pushState(null, '', '#' + to)
  window.scrollTo(0, 0)
  if (changeSource) await switchSource(to)
  else await render(to)
  if (wasOpen) $('view').focus({ preventScroll: true })
}
async function refresh(force = false) {
  if (refreshing || !logged) return
  refreshing = true
  const spin = document.querySelector('[data-action="refresh"] svg')
  spin?.classList.add('spin')
  try {
    const fresh = await api('status', { source: period })
    const changed = state.active !== fresh.active || state.switch?.Phase !== fresh.switch?.Phase
    state = fresh
    drawSwitch()
    chromeUI()
    online = true
    if (changed) chromeUI()
    $('uptime').textContent = upTime(state.current.Uptime)
    if (page === 'overview') {
      if (changed || force) $('view').innerHTML = overview()
      updateOverview()
    }
    if (page === 'logs' && (!paused || force)) await loadLog()
    if (force && page === 'backups') await render(page)
    if (force && page === 'settings') await render(page)
  } catch (e) {
    online = false
    if (force) toast(e.message, true)
  } finally {
    if ($('offline')) $('offline').hidden = online
    refreshing = false
    setTimeout(() => spin?.classList.remove('spin'), 480)
  }
}
function startPoll() {
  clearInterval(poll)
  let last = Date.now()
  poll = setInterval(() => {
    const cadence = page === 'logs' && !paused ? 1000 : interval * 1000
    if (!document.hidden && (state?.switch?.Busy || Date.now() - last >= cadence)) {
      last = Date.now()
      refresh()
    }
  }, 1000)
  clearInterval(updatePoll)
  updatePoll = setInterval(async () => {
    if (!logged || checkingUpdates) return
    try {
      if (updateState?.job?.busy) {
        const job = await api('updateStatus')
        const wasBusy = updateState.job.busy
        updateState.job = job
        if ($('modal').open && $('modal').querySelector('.updateProgressBody')) updateProgressDialog(job)
        if (wasBusy && !job.busy) {
          toast(job.message, !['done', 'rolledBack'].includes(job.phase))
          await checkUpdates()
          await refresh(true)
        }
      } else if (Date.now() - updateCheckAt > 6 * 60 * 60 * 1000) await checkUpdates()
    } catch (_) { /* The next poll retries after a panel restart. */ }
  }, 1000)
}
async function init() {
  try {
    state = await api('status', { source: period })
    logged = true
    $('workspace').hidden = false
    drawSwitch()
    const start = location.hash.slice(1)
    await render(Object.hasOwn(pages, start) ? start : 'overview')
    startPoll()
    checkUpdates().catch(() => {})
  } catch (e) {
    if (!$('auth')) toast(e.message, true)
  }
}
document.addEventListener('click', async (ev) => {
  const b = ev.target.closest('[data-action]')
  if (!b || locked || b.disabled) return
  const [a, arg] = b.dataset.action.split(':')
  try {
    switch (a) {
      case 'close':
        $('modal').close()
        break
      case 'menu':
        if (drawer.matches) setMenu(!document.body.classList.contains('open'))
        else {
          document.body.classList.toggle('compact')
          chromeUI()
          document.querySelector('#bar [data-action="menu"]')?.focus({ preventScroll: true })
        }
        setTimeout(drawGraph, 100)
        break
      case 'go':
        await go(arg)
        break
      case 'theme':
        dark = !dark
        localStorage.theme = dark ? 'dark' : 'light'
        applyTheme()
        chromeUI()
        if (page === 'settings') await render(page)
        break
      case 'logout':
        if (canLeave()) {
          await api('logout')
          location.reload()
        }
        break
      case 'refresh':
        await refresh(true)
        if (
          ['xray', 'mihomo', 'rules', 'nodes', 'subscriptions'].includes(page) &&
          !isDirty() &&
          !pendingLinks.trim() &&
          !$('links')?.value.trim()
        )
          await render(page)
        break
      case 'period':
        period = arg
        await refresh(true)
        break
      case 'switchChoice':
        await decideCore(arg)
        break
      case 'diagnose':
        await diagnostics()
        break
      case 'dnsDiag':
        await dnsDiag()
        break
      case 'mihomoLive':
        await mihomoLive()
        break
      case 'showDiff':
        showDiff()
        break
      case 'assemble':
        await openAssembler()
        break
      case 'changePassword':
        changePassword()
        break
      case 'updates':
        await updates()
        break
      case 'refreshUpdates':
        b.disabled = true
        try { await updates() } finally { if (b.isConnected) b.disabled = false }
        break
      case 'installUpdate':
        confirmUpdate(arg, updateState?.components?.find(c => c.component === arg)?.latest)
        break
      case 'restoreUpdate': {
        const [, id, component] = b.dataset.action.split(':')
        confirmUpdate(component, id, true)
        break
      }
      case 'service':
        if (arg === 'xray' || arg === 'mihomo') trialDialog(arg)
        else service(arg)
        break
      case 'pause':
        paused = !paused
        await render(page)
        break
      case 'logSettings':
        await logSettings()
        break
      case 'exportLogs':
        download(
          source + '.log',
          filtered()
            .map((r) => [r.T ? date(r.T) : '', r.Level, r.Source, r.Message].join(' '))
            .join('\n'),
        )
        break
      default:
        await configAction(a, arg, b)
    }
  } catch (e) {
    toast(e.message, true)
  }
})
window.addEventListener('popstate', () => {
  if (!logged) return
  if (document.body.classList.contains('open')) setMenu(false, false)
  const next = location.hash.slice(1)
  if (canSwitchSource(next)) switchSource(next)
  else if (canLeave()) render(Object.hasOwn(pages, next) ? next : 'overview')
  else history.pushState(null, '', '#' + page)
})
window.addEventListener('beforeunload', (e) => {
  if (isDirty() || pendingLinks.trim() || $('links')?.value.trim()) {
    e.preventDefault()
    e.returnValue = true
  }
})
window.addEventListener('DOMContentLoaded', init)
