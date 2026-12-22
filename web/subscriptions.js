'use strict'
let feedIndex = [],
  feedCurrent = null,
  feedParsed = null,
  feedSelection = new Set(),
  feedPage = 0
let feedWorking = false,
  feedQuery = '',
  feedFilter = '',
  feedMemory = new Map(),
  sampleLoaded = false
const feedPerPage = 12
function clearFeedSession() {
  pingState = null
  feedMemory.clear()
  sampleLoaded = false
  feedCurrent = feedParsed = null
  feedIndex = []
  feedSelection.clear()
}
const feedKey = (n) => [n.kind, n.address, n.port, n.net, n.tag].join('\n')
function sampleFeed() {
  const hosts = ['ams', 'ber', 'hel', 'par', 'sto', 'vie']
  const cities = ['🇳🇱 Амстердам', '🇩🇪 Берлин', '🇫🇮 Хельсинки', '🇫🇷 Париж', '🇸🇪 Стокгольм', '🇦🇹 Вена']
  const links = hosts.map((h, i) => {
    const server = h + '.example.org',
      tag = encodeURIComponent(cities[i]),
      uuid = '00000000-0000-4000-8000-00000000000' + (i + 1)
    if (i === 2)
      return (
        'trojan://synthetic-example@' +
        server +
        ':443?security=tls&type=grpc&serviceName=office&sni=' +
        server +
        '#' +
        tag
      )
    if (i === 3) return 'ss://' + btoa('aes-256-gcm:synthetic-example') + '@' + server + ':8388#' + tag
    if (i === 4)
      return (
        'vmess://' +
        btoa(
          JSON.stringify({
            v: '2',
            ps: 'Stockholm',
            add: server,
            port: 443,
            id: uuid,
            aid: 0,
            net: 'ws',
            tls: 'tls',
            sni: server,
            path: '/ws',
          }),
        )
      )
    return (
      'vless://' +
      uuid +
      '@' +
      server +
      ':443?security=' +
      (i === 5 ? 'tls' : 'reality&pbk=' + 'a'.repeat(43) + '&fp=chrome&sid=1234') +
      '&type=' +
      (i ? 'tcp' : 'xhttp&path=%2Fapi%2F&mode=auto&x_padding_bytes=100-1000') +
      '&sni=' +
      server +
      '#' +
      tag
    )
  })
  return {
    id: 'sample',
    name: 'Европа',
    host: 'Демо-подписка',
    text: btoa(links.join('\n')),
    updated: Date.now() / 1000,
    usage: {
      Download: 26488380620,
      Upload: 3255002780,
      Total: 107374182400,
      Expire: Date.now() / 1000 + 26 * 86400,
    },
  }
}
function installFeed(data, parsed) {
  const same = data.id === feedCurrent?.id
  if (!same) {
    feedQuery = ''
    feedFilter = ''
    feedSelection.clear()
  }
  feedCurrent = data
  feedParsed = parsed
  resetPings(data, parsed)
  feedPage = 0
  const keys = new Set(parsed.nodes.map(feedKey))
  feedSelection = new Set([...feedSelection].filter((k) => keys.has(k)))
  if (!parsed.nodes.some((n) => n.kind === feedFilter)) feedFilter = ''
}
async function mountSubscriptions(token) {
  const host = $('studio')
  host.innerHTML = '<section id="feedView" class="card subCard"></section><div id="pairInfo"></div>'
  if (state.demo && !sampleLoaded) {
    sampleLoaded = true
    const demo = sampleFeed()
    feedMemory.set(demo.id, demo)
  }
  feedIndex = [...feedMemory.values(), ...(state.demo ? [] : await api('feedList'))].sort(
    (a, b) => b.updated - a.updated,
  )
  if (token !== renderID) return
  const active = feedIndex.find((f) => f.id === feedCurrent?.id) || feedIndex[0]
  if (!active) {
    feedCurrent = feedParsed = null
    renderFeed()
    return
  }
  await openFeed(active.id, token)
}
async function openFeed(id, token = renderID) {
  const data = feedMemory.get(id) || (await api('feedOpen', { id }))
  if (token !== renderID) return
  try {
    installFeed(data, Feeds.parse(data.text, core))
  } catch (e) {
    feedCurrent = data
    feedParsed = { nodes: [], errors: [e.message], format: '—', duplicate: 0 }
    resetPings(data, feedParsed)
    feedSelection.clear()
  }
  renderFeed()
}
function renderFeed() {
  const host = $('feedView')
  if (!host) return
  if (!feedCurrent) {
    host.innerHTML = `<div class="feedStart">${icon('cloud-download', 34)}<h2>Подключите подписку</h2><p>Загрузите ссылку провайдера или файл, чтобы выбрать серверы для ${names[core]}.</p>${btn('feedNew', 'plus', 'Добавить подписку', 'primary')}${state.demo ? btn('feedSample', '', 'Загрузить демо', 'link') : ''}</div>`
    return
  }
  const d = feedCurrent,
    u = d.usage || {},
    spent = (u.Download || 0) + (u.Upload || 0)
  const expiry =
    u.Expire && u.Expire < 8640000000000 ? new Date(u.Expire * 1000).toLocaleDateString('ru-RU') : ''
  const protocols = [...new Set(feedParsed.nodes.map((n) => n.kind))]
  const skipped = feedParsed.errors,
    reason = [...new Set(skipped)].join(' · ')
  host.innerHTML = `<div class="feedTop"><div class="feedIdentity"><span class="feedIcon">${icon('cloud-download', 22)}</span><div class="feedTitle"><select id="feedSource" aria-label="Текущая подписка">${optionsHTML(
    feedIndex.map((f) => [f.id, f.name]),
    d.id,
  )}</select><small>${esc(d.host || 'Файл')} · ${esc(feedParsed.format)}</small></div></div>
 <div class="feedMeta">${expiry ? `<span class="${u.Expire < Date.now() / 1000 ? 'orange' : ''}">${icon('calendar-days', 15)}До ${expiry}</span>` : ''}${u.Total ? `<div class="feedQuota">${bytes(spent)} из ${bytes(u.Total)}<div><i style="width:${Math.min(100, (spent / u.Total) * 100)}%"></i></div></div>` : ''}</div>
 <div class="actions">${d.host ? btn('feedRefresh', 'refresh-cw', 'Обновить', 'small', 'id="refreshFeed"') : ''}${ib('feedDelete', 'trash-2', 'Удалить подписку')}</div></div>
 <div class="feedLine"><small>${icon('clock-3', 14)}Обновлено ${date(d.updated)}</small><small>${state.demo ? 'Только в этой вкладке' : feedMemory.has(d.id) ? 'Без сохранения' : state.trial ? 'До завершения теста' : 'Сохранено на роутере'}</small></div>
 ${skipped.length || feedParsed.duplicate ? `<div class="feedWarn">${icon('info', 16)}<span>${skipped.length ? 'Пропущено · ' + skipped.length + '. ' + esc(reason) : ''} ${feedParsed.duplicate ? 'Повторов · ' + feedParsed.duplicate : ''}</span></div>` : ''}
 <div class="feedTools"><h2>Серверы <span id="feedCount"></span></h2><div class="actions"><label class="search">${icon('search', 16)}<input id="feedQuery" type="search" autocomplete="off" placeholder="Название или адрес" value="${esc(feedQuery)}"></label><select id="feedProtocol" aria-label="Протокол">${optionsHTML([['', 'Все протоколы'], ...protocols.map((t) => [t, kindLabel(t)])], feedFilter)}</select></div></div>
 <div class="pingBar"><div id="pingInfo" aria-live="polite"></div>${btn('feedPing', 'activity', 'Проверить пинг', 'small', 'id="pingRun"')}</div>
 <div class="feedRow feedLabels"><input aria-label="Выбрать все найденные" id="feedAll" type="checkbox"><span>Сервер</span><span>Протокол</span><span>Транспорт</span><span>${btn('feedPingSort', '', 'TCP-пинг', 'link', 'id="pingSort" title="Сортировать по задержке"')}</span><span>В конфиге</span><span></span></div>
 <div id="feedRows"></div><div id="feedPager"></div>
 <div class="feedFooter"><div class="line"><strong id="feedChosen"></strong>${btn('feedClear', '', 'Снять выбор', 'link', 'id="feedClear"')}</div>
 <div class="actions">${btn('feedImport', 'plus', 'Добавить выбранные', '', 'id="feedImport"')}${btn('feedPool', 'split', 'Балансировщик', 'primary', 'id="feedPool"')}</div></div>`
  $('feedSource').onchange = async (e) => {
    const id = e.target.value
    e.target.value = d.id
    try {
      await openFeed(id)
    } catch (err) {
      toast(err.message, true)
    }
  }
  $('feedQuery').oninput = (e) => {
    feedQuery = e.target.value
    feedPage = 0
    renderFeedRows()
  }
  $('feedProtocol').onchange = (e) => {
    feedFilter = e.target.value
    feedPage = 0
    renderFeedRows()
  }
  $('feedAll').onchange = (e) => {
    for (const { n } of feedFiltered()) markFeed(n, e.target.checked)
    renderFeedRows()
  }
  renderFeedRows()
}
const kindLabel = (k) =>
  ({ vless: 'VLESS', vmess: 'VMess', ss: 'Shadowsocks', trojan: 'Trojan' })[k] || k
const feedFiltered = () =>
  feedParsed.nodes
    .map((n, i) => ({ n, i }))
    .filter(
      ({ n }) =>
        (!feedFilter || feedFilter === n.kind) &&
        [n.tag, n.address, n.net, n.sec, kindLabel(n.kind)]
          .join(' ')
          .toLowerCase()
          .includes(feedQuery.trim().toLowerCase()),
    )
function markFeed(n, value) {
  if (value) feedSelection.add(feedKey(n))
  else feedSelection.delete(feedKey(n))
}
function displayName(n) {
  const match = n.tag.match(/^([\u{1F1E6}-\u{1F1FF}]{2})\s*/u)
  const flag = match
    ? [...match[1]].map((c) => String.fromCharCode(c.codePointAt(0) - 0x1f1e6 + 65)).join('')
    : ''
  const rx = flag || (/^stockholm$/i.test(n.tag) ? 'SE' : '')
  const label = match ? n.tag.slice(match[0].length) || n.tag : n.tag
  return `<span class="feedFlag ${rx ? 'flag' + rx : ''}">${rx || icon('server', 16)}</span><span class="clip"><b title="${esc(label)}">${esc(label)}</b><div title="${esc(n.address)}">${esc(n.address)}:${n.port}</div></span>`
}
const feedMatch = (node, n) => {
  const server = node?.settings?.vnext?.[0] || node?.settings?.servers?.[0] || node?.settings || node
  return (
    nodeName(node) === n.tag &&
    nodeType(node) === (xray() && n.kind === 'ss' ? 'shadowsocks' : n.kind) &&
    (server?.address || server?.server) === n.address &&
    Number(server?.port) === n.port
  )
}
function renderFeedRows() {
  if (!$('feedRows') || !feedParsed) return
  const fast = pingSummary()
  const found = feedFiltered(),
    count = feedSelection.size,
    shown = found.filter(({ n }) => feedSelection.has(feedKey(n))).length
  if (pingState.sort) {
    const rank = (n) => {
      const ms = pingState.results.get(pingKey(n))
      return ms > 0 ? ms : Infinity
    }
    found.sort((a, b) => rank(a.n) - rank(b.n))
  }
  $('feedCount').textContent = found.length
  $('feedAll').checked = !!shown && shown === found.length
  $('feedAll').indeterminate = shown > 0 && shown < found.length
  $('feedAll').disabled = !found.length
  $('feedChosen').textContent = 'Выбрано · ' + count
  $('feedClear').hidden = !count
  $('feedImport').disabled = !count
  $('feedPool').disabled = count < 2
  $('feedPool').title = count < 2 ? 'Отметьте минимум два сервера' : 'Создать пул из выбранных серверов'
  const start = feedPage * feedPerPage
  const slice = found.slice(start, start + feedPerPage)
  let old = []
  try {
    old = allNodes()
  } catch {}
  $('feedRows').innerHTML =
    slice
      .map(({ n, i }) => {
        const checked = feedSelection.has(feedKey(n)),
          present = old.some((o) => feedMatch(o, n))
        const tech = n.net.toUpperCase(),
          sec = n.sec === 'reality' ? 'Reality' : n.sec === 'none' ? 'Без TLS' : n.sec.toUpperCase()
        return `<div class="feedRow ${checked ? 'picked' : ''}"><input type="checkbox" id="server${i}" data-index="${i}" aria-label="Выбрать ${esc(n.tag)}" ${checked ? 'checked' : ''}>
   <label for="server${i}" class="feedServer">${displayName(n)}</label><div><span class="protocol proto-${n.kind}">${esc(kindLabel(n.kind))}</span></div><div class="transport">${tech}<small>${esc(sec)} ${n.params?.pqv ? ' · PQV' : ''}</small></div>
   <div class="pingCell">${pingView(n, i, fast)}</div><div class="feedPresence">${present ? '<span class="green">' + icon('check', 15) + ' Да</span>' : '—'}</div>
   <div class="feedControls">${ib('feedDetails:' + i, 'info', 'Параметры сервера')}${btn('feedUse:' + i, '', 'Выбрать', 'small')}</div></div>`
      })
      .join('') ||
    empty(
      'Нет подходящих серверов',
      feedParsed.nodes.length
        ? 'Измените условия поиска'
        : 'Попробуйте другое ядро или обновите подписку',
    )
  for (const box of $('feedRows').querySelectorAll('input'))
    box.onchange = () => {
      markFeed(feedParsed.nodes[+box.dataset.index], box.checked)
      renderFeedRows()
      $(box.id)?.focus({ preventScroll: true })
    }
  $('feedPager').innerHTML =
    found.length > feedPerPage
      ? `<div class="actions end">${ib('feedPrev', 'chevron-left', 'Назад', !start ? 'disabled' : '')}<small>${feedPage + 1} / ${Math.ceil(found.length / feedPerPage)}</small>${ib('feedNext', 'chevron-right', 'Далее', start + feedPerPage >= found.length ? 'disabled' : '')}</div>`
      : ''
}
function newFeed() {
  dialog(
    'Добавить подписку',
    `<label>Название <small>необязательно</small><input id="newName" autocomplete="off" maxlength="60" placeholder="Моя подписка"></label>
 <div id="feedModes" class="seg">${btn('feedMode:url', '', 'Ссылка', 'chosen')}${btn('feedMode:paste', '', 'Текст')}${btn('feedMode:file', '', 'Файл')}</div>
 <label id="newURLBox">Ссылка подписки<input id="newURL" type="url" maxlength="8192" autocomplete="off" placeholder="https://…" spellcheck="false"></label>
 <label id="newPasteBox" hidden>Ссылки, Base64, JSON или YAML<textarea rows="5" autocomplete="off" id="newPaste" spellcheck="false" placeholder="vless://…&#10;vmess://…"></textarea></label>
 <label id="newFileBox" hidden>Файл подписки<input type="file" id="newFile" accept=".txt,.json,.yaml,.yml,.conf,.list,.base64"></label>
 <p class="hint">Поддерживаются VLESS, VMess, Trojan и Shadowsocks. После разбора выберите нужные серверы.</p>
 ${state.demo ? '<p class="feedWarn">Деморежим. Список подписки доступен до перезагрузки вкладки. Не сохраняйте реальные узлы в демоконфиг.</p>' : '<label class="checkRow"><input type="checkbox" id="rememberFeed" checked>' + (state.trial ? 'Сохранить ссылку и список до завершения теста' : 'Сохранить ссылку и список на роутере') + '</label>'}`,
    'Разобрать подписку',
    async () => {
      let url = '',
        text = '',
        name = $('newName').value.trim()
      if (!$('newURLBox').hidden) {
        url = $('newURL').value.trim().replace(/[\u200B\u200C\u200D\uFEFF]/g, '').replace(/\\([:.])/g, '$1')
        if (!/^https:\/\//i.test(url)) throw Error('Введите публичную HTTPS-ссылку на подписку')
      } else if (!$('newFileBox').hidden) {
        const f = $('newFile').files[0]
        if (!f || f.size > 1572864) throw Error('Выберите файл до 1,5 МиБ')
        text = await f.text()
        name = name || f.name
      } else text = $('newPaste').value.trim()
      if (!url && !text) throw Error('Введите данные подписки')
      const remember = !!$('rememberFeed')?.checked
      $('submit').textContent = 'Разбираю…'
      try {
        await updateFeed({ name, url, text, remember })
      } finally {
        if ($('submit')) $('submit').textContent = 'Разобрать подписку'
      }
    },
  )
}
async function updateFeed({ name, url = '', text = '', remember = false, previous = null }) {
  if (feedWorking) throw Error('Подождите завершения загрузки')
  feedWorking = true
  const token = renderID
  try {
    const req =
      previous && !feedMemory.has(previous.id)
        ? { id: previous.id, revision: previous.revision }
        : { url }
    const response =
      previous?.id === 'sample'
        ? sampleFeed()
        : url || previous?.host
          ? await api('feedFetch', { ...req, core })
          : { text, host: '', usage: {}, updated: Date.now() / 1000 }
    if (token !== renderID) return
    const parsed = Feeds.parse(response.text, core)
    const title = (name || response.name || response.host || 'Подписка ' + (feedIndex.length + 1)).slice(
      0,
      60,
    )
    const data = { ...response, name: title }
    if (remember && !state.demo) {
      const stored = await api('feedSave', {
        ...req,
        name: title,
        text: response.text,
        usage: response.usage,
      })
      Object.assign(data, stored)
    } else {
      data.id = previous?.id || 'session-' + Date.now()
      data.url = url
      feedMemory.set(data.id, data)
    }
    if (token !== renderID) return
    feedIndex = [data, ...feedIndex.filter((d) => d.id !== data.id)]
    installFeed(data, parsed)
    renderFeed()
    toast('Загружено серверов · ' + parsed.nodes.length)
  } finally {
    feedWorking = false
  }
}
function feedPlan(nodes) {
  if (!nodes.length || nodes.length > 100) throw Error('Выберите от 1 до 100 серверов')
  const old = allNodes(),
    namesUsed = new Set([...old.map(nodeName), ...extraNames()])
  const names = [],
    changes = [],
    updates = []
  for (const n of nodes) {
    const copy = { ...n },
      idx = old.findIndex((r) => feedMatch(r, n))
    if (idx < 0) {
      let i = 2
      while (
        namesUsed.has(copy.tag) ||
        names.includes(copy.tag) ||
        ['direct', 'block', 'reject', 'dns'].includes(copy.tag.toLowerCase())
      )
        copy.tag = i++ + ' · ' + n.tag
    }
    const value = Feeds.convert(copy, core)
    names.push(copy.tag)
    namesUsed.add(copy.tag)
    if (idx >= 0 && JSON.stringify(old[idx]) === JSON.stringify(value)) continue
    if (idx >= 0) updates.push(copy.tag)
    changes.push({ idx, value })
  }
  let text = draft
  if (xray()) {
    for (const { idx, value } of changes) text = jsonEdit(text, ['outbounds', idx], value)
    parseJSON(text)
  } else if (changes.length) {
    const yaml = yamlDoc(text)
    if (!yaml.get('proxies')) yaml.set('proxies', yaml.createNode([]))
    const list = yaml.get('proxies')
    for (const { idx, value } of changes) {
      if (idx < 0) list.add(yaml.createNode(value))
      else list.items[idx] = yaml.createNode(value)
    }
    text = yaml.toString({ lineWidth: 0 })
    yamlDoc(text)
  }
  const warningCount = nodes.filter((n) => n.warnings.length).length
  const notice =
    (updates.length
      ? '. Будут заменены настройки узлов с тем же адресом и тегом · ' + updates.join(', ')
      : '') + (warningCount ? '. Есть замечания к параметрам · ' + warningCount : '')
  return { names, text, notice }
}
function applyFeedPlan(plan, route = null) {
  if (route && file !== route.file) {
    draft = plan.text
    routeDraft = route
  } else draft = route?.text || plan.text
  lastImported = plan.names
  feedSelection.clear()
  group = 'proxies'
  $('result').hidden = true
  showList()
  toast(
    isDirty() ? 'Изменения в черновике. Проверьте и сохраните их.' : 'Эти серверы уже в конфигурации',
  )
}
async function useFeedServer(n, plan = feedPlan([n])) {
  const name = plan.names[0],
    x = xray(),
    token = renderID
  let doc,
    rules = []
  try {
    doc = await routingDoc(plan.text)
    rules =
      (x ? parseJSON(doc.text).routing?.rules : yamlDoc(doc.text).toJS({ maxAliasCount: 50 }).rules) ||
      []
  } catch {
    doc = null
  }
  if (token !== renderID) return
  const preview = rules
    .map((r, i) => {
      if (x ? !r || !(r.outboundTag || r.balancerTag) : !yRoute(r)) return ''
      const target = x ? r.outboundTag : yRoute(r).to
      return `<label class="checkRow"><input type="checkbox" value="${i}" ${target === name ? 'checked disabled' : ''}><span>${esc(routeDetail(r))}</span></label>`
    })
    .join('')
  dialog(
    'Выбрать сервер',
    `<div class="feedInfo">${displayName(n)}</div><p class="hint">Тег в конфигурации · ${esc(name + plan.notice)}</p>
 ${n.warnings.length ? '<p class="orange">' + esc(n.warnings.join('. ')) + '</p>' : ''}
 <h3>Направить через этот сервер</h3><div class="checkGroup" id="singleRules">${preview || '<small>Правил для смены направления нет</small>'}</div>
 <small>Меняются только отмеченные правила. При пустом выборе сервер просто добавится в конфигурацию.</small>`,
    'Применить к черновику',
    () => {
      const targets = [...$('singleRules').querySelectorAll('input:checked:not(:disabled)')].map((e) =>
        Number(e.value),
      )
      if (!doc || !targets.length) return applyFeedPlan(plan)
      let text = doc.text
      if (x) {
        for (const i of targets) {
          const rule = { ...rules[i], outboundTag: name }
          delete rule.balancerTag
          text = jsonEdit(text, ['routing', 'rules', i], rule)
        }
      } else {
        const yaml = yamlDoc(text)
        for (const i of targets) {
          const r = yRoute(rules[i])
          r.parts[r.pos] = name
          yaml.setIn(['rules', i], r.parts.join(','))
        }
        text = yaml.toString({ lineWidth: 0 })
      }
      applyFeedPlan(plan, { ...doc, text })
    },
  )
}
async function feedAction(a, arg) {
  const current = feedCurrent
  if (feedWorking) return
  switch (a) {
    case 'feedPing':
      await runFeedPing(arg)
      break
    case 'feedPingSort':
      pingState.sort = !pingState.sort
      feedPage = 0
      renderFeedRows()
      break
    case 'feedShortcut':
      editCore = core
      await go('subscriptions')
      break
    case 'feedNew':
      newFeed()
      break
    case 'feedSample':
      sampleLoaded = false
      await mountSubscriptions(renderID)
      break
    case 'feedMode':
      for (const [key, id] of [
        ['url', 'newURLBox'],
        ['paste', 'newPasteBox'],
        ['file', 'newFileBox'],
      ])
        $(id).hidden = key !== arg
      for (const b of $('feedModes').children)
        b.classList.toggle('chosen', b.dataset.action === 'feedMode:' + arg)
      break
    case 'feedUse':
      await useFeedServer(feedParsed.nodes[+arg])
      break
    case 'feedDetails': {
      const n = feedParsed.nodes[+arg]
      dialog(
        'Параметры сервера',
        `<div class="feedInfo">${displayName(n)}</div>${Object.entries({
          Протокол: kindLabel(n.kind),
          Транспорт: n.net.toUpperCase(),
          Защита: n.sec,
          SNI: n.params?.sni,
          Режим: n.params?.mode,
          Flow: n.params?.flow,
          'Проверка ML-DSA-65': n.params?.pqv ? 'Включена' : null,
          'XHTTP Padding': n.extra?.xPaddingBytes,
        })
          .filter(([k, v]) => v)
          .map(([k, v]) => `<div class="setting">${k}<b>${esc(v)}</b></div>`)
          .join('')}<small>${esc(n.warnings.join('. '))}</small>`,
      )
      break
    }
    case 'feedClear':
      feedSelection.clear()
      renderFeedRows()
      break
    case 'feedNext':
    case 'feedPrev':
      feedPage += a === 'feedNext' ? 1 : -1
      renderFeedRows()
      break
    case 'feedPool':
    case 'feedImport': {
      const plan = feedPlan(feedParsed.nodes.filter((n) => feedSelection.has(feedKey(n))))
      if (a === 'feedPool') await balancer(plan)
      else
        dialog(
          'Добавить в конфигурацию?',
          `<p>${esc(plan.names.join(', ') + plan.notice)}</p><p class="hint">Серверы добавятся в черновик. Правила маршрутизации останутся прежними.</p>`,
          'Добавить',
          () => applyFeedPlan(plan),
        )
      break
    }
    case 'feedRefresh': {
      const b = $('refreshFeed')
      b.disabled = true
      b.querySelector('svg').classList.add('spin')
      $('feedSource').disabled = true
      try {
        await updateFeed({
          name: current.name,
          url: current.url,
          remember: !feedMemory.has(current.id),
          previous: current,
        })
      } finally {
        b.disabled = false
        b.querySelector('svg').classList.remove('spin')
        if ($('feedSource')) $('feedSource').disabled = false
      }
      break
    }
    case 'feedDelete':
      dialog(
        'Удалить подписку?',
        `Удалить «${esc(current.name)}» и сохранённый список? Импортированные серверы и их правила останутся в конфигурации.`,
        'Удалить',
        async () => {
          if (!feedMemory.delete(current.id))
            await api('feedDelete', { id: current.id, revision: current.revision })
          feedCurrent = feedParsed = null
          feedSelection.clear()
          await mountSubscriptions(renderID)
          renderFeedRows()
        },
        true,
      )
      break
  }
}
