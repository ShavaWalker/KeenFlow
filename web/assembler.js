'use strict'

const ConfigAssembler = (() => {
  const clone = (v) => JSON.parse(JSON.stringify(v))
  const object = (v) => v !== null && typeof v === 'object' && !Array.isArray(v)
  const badKey = (k) => ['__proto__', 'prototype', 'constructor'].includes(k)
  const service = (p) => ['freedom', 'blackhole', 'dns', 'loopback', 'direct', 'reject'].includes(p)
  const nameOf = (v, core) => core === 'xray' ? v?.tag : v?.name

  function merge(a, b, path = '') {
    if (object(a) && object(b)) {
      for (const [k, v] of Object.entries(b)) {
        if (badKey(k)) throw Error('Недопустимый ключ: ' + k)
        const next = path ? path + '.' + k : k
        a[k] = Object.hasOwn(a, k) ? merge(a[k], v, next) : clone(v)
      }
      return a
    }
    if (Array.isArray(a) && Array.isArray(b)) return a.concat(clone(b))
    if (JSON.stringify(a) === JSON.stringify(b)) return a
    throw Error('Конфликт значений в ' + path + '. Выберите один источник.')
  }

  function catalog(root, core) {
    const x = core === 'xray'
    const list = (v) => Array.isArray(v) ? v : []
    const nodes = list(root[x ? 'outbounds' : 'proxies'])
      .filter((n) => nameOf(n, core))
      .map((n) => ({ name: nameOf(n, core), proxy: !service(n.protocol || n.type) }))
    const groups = list(x ? root.routing?.balancers : root['proxy-groups'])
      .filter((g) => nameOf(g, core))
      .map((g) => ({ name: nameOf(g, core), kind: 'group' }))
    return {
      proxies: nodes.filter((n) => n.proxy).map((n) => n.name),
      targets: [...nodes.map((n) => ({ name: n.name, kind: 'proxy' })), ...groups],
      providers: !x && object(root['proxy-providers']) ? Object.keys(root['proxy-providers']) : [],
    }
  }

  function xrayLinkFormat(node, legacy) {
    const n = clone(node), s = n.settings
    if (!legacy || !object(s) || s.vnext || s.servers) return n
    if (!['vless', 'vmess', 'trojan', 'shadowsocks'].includes(n.protocol)) return n
    const { address, port, ...options } = s
    if (!address || !port) throw Error('У сервера нет адреса или порта')
    if (['vless', 'vmess'].includes(n.protocol))
      n.settings = { vnext: [{ address, port, users: [options] }] }
    else n.settings = { servers: [{ address, port, ...options }] }
    return n
  }

  function build({ core, parts, nodes = [], providers = [], legacy = false, mark = null, group, domains = [], target, fallback = false }) {
    const x = core === 'xray'
    let root = {}
    for (const part of parts) {
      if (badKey(part.key)) throw Error('Недопустимый ключ конфигурации')
      root = merge(root, { [part.key]: part.value })
    }
    const nodeKey = x ? 'outbounds' : 'proxies'
    const existing = root[nodeKey] || []
    if (!Array.isArray(existing)) throw Error(nodeKey + ' должен быть массивом')
    const names = existing.map((n) => nameOf(n, core)).filter(Boolean)
    if (new Set(names).size !== names.length) throw Error('Повторяются имена в ' + nodeKey)
    if (nodes.length) {
      root[nodeKey] = [...existing]
      for (const raw of nodes) {
        const n = x ? xrayLinkFormat(raw, legacy) : clone(raw)
        const name = nameOf(n, core)
        if (!name) throw Error('У сервера нет имени')
        const old = root[nodeKey].find((v) => nameOf(v, core) === name)
        if (old) {
          if (JSON.stringify(old) !== JSON.stringify(n)) throw Error('Повторяется имя сервера: ' + name)
        } else root[nodeKey].push(n)
      }
    }
    if (mark !== null) {
      if (!Number.isInteger(mark) || mark < 1 || mark > 2147483647) throw Error('Некорректная метка маршрутизации')
      if (x) {
        for (const n of root.outbounds || []) {
          if (!n.protocol || ['blackhole', 'loopback', 'dns'].includes(n.protocol)) continue
          n.streamSettings ||= {}
          n.streamSettings.sockopt ||= {}
          n.streamSettings.sockopt.mark = mark
        }
      } else root['routing-mark'] = mark
    }
    if (providers.length) {
      if (x) throw Error('Провайдеры подписок поддерживаются только Mihomo')
      root['proxy-providers'] ||= {}
      if (!object(root['proxy-providers'])) throw Error('proxy-providers должен быть объектом')
      const entries = root['proxy-providers']
      const paths = new Set(Object.values(entries).map((v) => v?.path))
      let index = 1
      for (const p of providers) {
        if (!p.name || badKey(p.name) || !/^[\p{L}\d_-]+$/u.test(p.name) || Object.hasOwn(entries, p.name))
          throw Error('Некорректное или повторяющееся имя провайдера: ' + p.name)
        if (!/^https:\/\/[^\s/?#@]+(?:[/?#][^\s]*)?$/i.test(p.url) ||
          !/^https?:\/\/[^/\s]+/i.test(p.checkURL) || !Number.isInteger(p.interval) || p.interval < 1 || p.interval > 86400)
          throw Error('Проверьте HTTPS-ссылку и параметры проверки провайдера')
        while (paths.has('./providers/keenflow-' + index + '.yaml')) index++
        const path = './providers/keenflow-' + index++ + '.yaml'
        paths.add(path)
        entries[p.name] = { type: 'http', url: p.url, path, interval: 43200,
          'health-check': { enable: true, url: p.checkURL, interval: p.interval } }
      }
    }
    let cat = catalog(root, core)
    if (group) {
      const { name, members, url, interval } = group
      const use = group.providers || []
      const strategy = group.type || (x ? 'leastPing' : 'url-test')
      if (!name || name.includes(',') || (!x && ['DIRECT', 'REJECT', 'PASS', 'GLOBAL'].includes(name)) ||
        cat.targets.some((t) => t.name === name))
        throw Error('Укажите уникальное имя группы')
      if ((!members.length && (x || !use.length)) || members.some((m) => !cat.proxies.includes(m)) ||
        use.some((p) => !cat.providers.includes(p)))
        throw Error('Выберите серверы для группы')
      if (strategy !== 'select' && (!/^https?:\/\/[^/\s]+/i.test(url) || !Number.isInteger(interval) || interval < 1 || interval > 86400))
        throw Error('Проверьте URL и интервал группы')
      if (x) {
        if (!['leastPing', 'leastLoad', 'roundRobin', 'random'].includes(strategy)) throw Error('Неизвестная стратегия Xray')
        if (group.fallback && !cat.targets.some((t) => t.kind === 'proxy' && t.name === group.fallback))
          throw Error('Резервный выход Xray не найден')
        if (root.burstObservatory) throw Error('Существующий burstObservatory требует ручной настройки')
        const tags = (root.outbounds || []).map((n) => n.tag).filter(Boolean)
        if (members.some((m) => tags.some((t) => !members.includes(t) && t.startsWith(m))))
          throw Error('Префикс тега захватывает другие выходы Xray')
        root.routing ||= {}
        root.routing.balancers ||= []
        root.routing.balancers.push({ tag: name, selector: members, strategy: { type: strategy },
          ...(group.fallback ? { fallbackTag: group.fallback } : {}) })
        root.observatory ||= { enableConcurrency: true }
        root.observatory.probeUrl = url
        root.observatory.probeInterval = interval + 's'
        root.observatory.subjectSelector = [...new Set([...(root.observatory.subjectSelector || []), ...members])]
      } else {
        if (!['select', 'url-test', 'fallback', 'load-balance'].includes(strategy)) throw Error('Неизвестный тип группы Mihomo')
        root['proxy-groups'] ||= []
        root['proxy-groups'].push({ name, type: strategy,
          ...(members.length ? { proxies: members } : {}), ...(use.length ? { use } : {}),
          ...(strategy !== 'select' ? { url, interval, lazy: false } : {}),
          ...(strategy === 'url-test' ? { tolerance: 50 } : {}),
        })
      }
      cat = catalog(root, core)
    }
    if (domains.length || fallback) {
      const valid = cat.targets.some((t) => t.name === target?.name && t.kind === target?.kind)
      if (!valid && !( !x && target?.kind === 'proxy' && ['DIRECT', 'REJECT', 'PASS'].includes(target?.name)))
        throw Error('Выберите существующий выход для маршрутизации')
      if (domains.some((d) => !/^(?:[\p{L}\d_-]+\.)+[\p{L}\d-]+$/u.test(d)))
        throw Error('Введите домены без протокола и пути')
      const list = [...new Set(domains.map((d) => d.toLowerCase()))]
      if (x) {
        root.routing ||= {}
        root.routing.rules ||= []
        const dest = target.kind === 'group' ? { balancerTag: target.name } : { outboundTag: target.name }
        if (list.length) root.routing.rules.unshift({ type: 'field', domain: list.map((d) => 'domain:' + d), ...dest })
        if (fallback) {
          const rule = { type: 'field', network: 'tcp,udp', ...dest }
          const i = root.routing.rules.findIndex((r) =>
            r && (!r.type || r.type === 'field') &&
            Object.keys(r).every((k) => ['type', 'network', 'outboundTag', 'balancerTag'].includes(k)) &&
            ['tcp,udp', 'udp,tcp'].includes(r.network))
          if (i < 0) root.routing.rules.push(rule)
          else root.routing.rules[i] = rule
        }
      } else {
        root.rules ||= []
        if (list.length) root.rules.unshift(...list.map((d) => 'DOMAIN-SUFFIX,' + d + ',' + target.name))
        if (fallback) {
          const i = root.rules.findIndex((r) => typeof r === 'string' && r.startsWith('MATCH,'))
          if (i < 0) root.rules.push('MATCH,' + target.name)
          else root.rules[i] = 'MATCH,' + target.name
        }
      }
    }
    return root
  }
  return { merge, catalog, xrayLinkFormat, build }
})()

async function openAssembler() {
  const c = core, token = renderID, sources = []
  for (const f of files[c] || []) {
    try {
      const text = f === file ? draft : c === 'xray' && routeDraft?.file === f
        ? routeDraft.text : (await api('read', { core: c, file: f })).text
      const root = c === 'xray' ? parseJSON(text) : yamlDoc(text).toJS({ maxAliasCount: 50 })
      if (!root || typeof root !== 'object' || Array.isArray(root)) throw Error('Нужен объект конфигурации')
      sources.push({ file: f, entries: Object.entries(root) })
    } catch (e) {
      sources.push({ file: f, error: e.message, entries: [] })
    }
    if (token !== renderID) return
  }
  const x = c === 'xray', title = names[c]
  const defaultFile = !x && sources.some((s) => s.file === 'config.yaml') ? 'config.yaml' : ''
  const parts = sources.flatMap((s) => s.entries.map(([key, value]) => ({
    file: s.file, key, value, checked: !defaultFile || s.file === defaultFile,
  })))
  let html = '', offset = 0
  for (const s of sources) {
    html += '<div class="assemblySource"><b>' + esc(s.file) + '</b>'
    if (s.error) html += '<small class="error">' + esc(s.error) + '</small>'
    for (const [key] of s.entries) {
      html += '<label class="checkRow"><input type="checkbox" data-part="' + offset + '" ' +
        (parts[offset].checked ? 'checked' : '') + '><span>' + esc(key) + '</span></label>'
      offset++
    }
    html += '</div>'
  }
  let output = '', lastInput = null, rows = [], parseError = '', memberKey = '', targetKey = ''
  let providerKey = '', providerError = '', newProviders = []
  let targets = [], targetTouched = false
  const members = new Set(), seenMembers = new Set()
  const providerMembers = new Set(), seenProviders = new Set()
  const extension = x ? 'json' : 'yaml'
  dialog(
    'Генератор конфига · ' + title,
    '<div class="wideForm assembly">' +
      '<p class="hint">Соберите файл из выбранных секций. Исходные файлы и работа ядра не изменятся.</p>' +
      '<div class="assemblyGrid"><section><div class="between"><h3>Секции файлов</h3>' +
      '<button type="button" class="link" id="assemblyAll">Выбрать все</button></div>' +
      '<div class="checkGroup assemblyParts">' + (html || '<small>Файлы не найдены</small>') + '</div>' +
      (x ? '<label>Формат новых выходов<select id="assemblyFormat"><option value="auto">По версии Xray</option><option value="legacy">Вложенный</option><option value="flat">Плоский</option></select></label>' : '') +
      '<label class="checkRow"><input type="checkbox" id="assemblyMark">' + (x ? 'Метка сокетов выходов Xray' : 'Глобальная routing-mark Mihomo') + '</label>' +
      '<div id="assemblyMarkFields" hidden><label>Значение метки<input id="assemblyMarkValue" type="number" min="1" max="2147483647" value="255"></label>' +
      '<small>255 используется для xkeen -pr. Для PBR укажите код политики Keenetic.</small></div>' +
      '</section><section><div class="between"><h3>Прокси-серверы</h3>' +
      '<button type="button" class="link" id="assemblyReveal">Показать</button></div>' +
      '<label>Ссылки, JSON или YAML<textarea id="assemblyLinks" class="conceal" rows="4" spellcheck="false" autocomplete="off" placeholder="vless://…&#10;vmess://…"></textarea></label>' +
      '<div id="assemblyRows" class="checkGroup"></div><small id="assemblyParse" role="status"></small>' +
      (!x ? '<h3>Провайдеры подписок</h3><label>Имя | HTTPS-ссылка, по одной строке<textarea id="assemblyProviderURLs" class="conceal" rows="3" autocomplete="off" placeholder="sub-1 | https://example.org/sub"></textarea></label>' +
        '<button type="button" class="link" id="assemblyProviderReveal">Показать ссылки</button>' +
        '<label>URL проверки провайдеров<input id="assemblyProviderCheckURL" value="https://www.gstatic.com/generate_204"></label>' +
        '<label>Интервал проверки, с<input id="assemblyProviderInterval" type="number" min="1" max="86400" value="300"></label>' +
        '<small id="assemblyProviderStatus" role="status"></small>' : '') +
      '</section></div>' +
      '<section class="assemblyRouting"><label class="checkRow"><input type="checkbox" id="assemblyGroup">' +
      (x ? 'Создать балансировщик Xray' : 'Создать группу Mihomo') + '</label>' +
      '<div id="assemblyGroupFields" hidden><div class="fields">' +
      '<label>Имя группы<input id="assemblyGroupName" value="auto"></label>' +
      '<label>' + (x ? 'Стратегия Xray' : 'Тип группы') + '<select id="assemblyGroupType">' +
      (x ? '<option value="leastPing">Минимальная задержка</option><option value="leastLoad">leastLoad</option><option value="roundRobin">По очереди</option><option value="random">Случайный</option>' :
        '<option value="url-test">Быстрейший · url-test</option><option value="fallback">Резервирование · fallback</option><option value="select">Ручной выбор · select</option><option value="load-balance">Балансировка · load-balance</option>') +
      '</select></label></div><div id="assemblyProbeFields"><label>Интервал, с<input id="assemblyInterval" type="number" min="1" max="86400" value="30"></label>' +
      '<label>URL проверки<input id="assemblyURL" value="https://www.gstatic.com/generate_204"></label>' +
      (x ? '<small>URL и интервал общие для всех групп Xray.</small>' : '') +
      '</div>' + (x ? '<label>Выход при недоступности всех серверов<select id="assemblyBackupTag"></select></label>' : '') +
      '<h3>Серверы группы</h3><div id="assemblyMembers" class="checkGroup"></div>' +
      (!x ? '<h3>Провайдеры группы</h3><div id="assemblyProviders" class="checkGroup"></div>' : '') + '</div>' +
      '<label>Домены для маршрутизации<textarea id="assemblyDomains" rows="2" placeholder="example.org&#10;example.net"></textarea></label>' +
      '<label>Направить через<select id="assemblyTarget"></select></label>' +
      '<label class="checkRow"><input type="checkbox" id="assemblyFallback">Направить через этот выход остальной трафик</label>' +
      '<small>Правила для доменов добавляются в начало. Остальной трафик направляется в конец списка или заменяет существующее общее правило.</small></section>' +
      '<section><div class="between"><h3>Предпросмотр · ' + extension.toUpperCase() + '</h3>' +
      '<div class="actions"><button type="button" class="small" id="assemblyShow" aria-expanded="false">Развернуть</button>' +
      '<button type="button" class="small" id="assemblyCopy">Скопировать</button></div></div>' +
      '<div id="assemblyStatus" class="hint" role="status"></div>' +
      '<div id="assemblyPreview" class="assemblyPreview"><textarea id="assemblyOutput" aria-label="Предпросмотр конфигурации" readonly rows="9" spellcheck="false"></textarea></div>' +
      '<small>Результат может содержать пароли и ключи.</small></section></div>',
    'Скачать конфиг',
    () => {
      refresh()
      if (!output) throw Error('Исправьте ошибки сборки')
      download(c + '-generated.' + extension, output)
    },
  )

  const preview = CodeMirror.fromTextArea($('assemblyOutput'), {
    mode: x ? { name: 'javascript', json: true } : 'yaml', theme: 'keen',
    lineNumbers: true, lineWrapping: true, readOnly: true, tabSize: 2,
  })
  preview.getInputField().setAttribute('aria-label', 'Предпросмотр конфигурации')
  let previewText = ''

  function selectedParts() {
    return [...document.querySelectorAll('[data-part]:checked')]
      .map((el) => parts[Number(el.dataset.part)])
  }
  function parseLinks() {
    const text = $('assemblyLinks').value.trim()
    if (text === lastInput) return
    lastInput = text
    rows = []
    parseError = ''
    try {
      if (text) {
        const parsed = Feeds.parse(text, c)
        rows = parsed.nodes
        if (parsed.errors.length) parseError = 'Не разобрано записей · ' + parsed.errors.length + '. ' + parsed.errors[0]
      }
    } catch (e) {
      parseError = e.message
    }
    $('assemblyRows').innerHTML = rows.map((n, i) =>
      '<label class="checkRow"><input type="checkbox" data-node="' + i + '" checked>' +
      '<span>' + esc(n.tag) + ' · ' + esc(n.address) + ':' + esc(n.port) + '</span></label>').join('')
    $('assemblyParse').textContent = parseError || (rows.length ? 'Серверов разобрано · ' + rows.length : '')
    $('assemblyParse').className = parseError ? 'error' : 'hint'
  }
  function selectedNodes() {
    return [...$('assemblyRows').querySelectorAll('[data-node]:checked')].map((e) => rows[Number(e.dataset.node)])
  }
  function parseProviders(existing) {
    newProviders = []
    providerError = ''
    if (x) return
    const names = new Set(existing)
    let index = 1
    for (const line of $('assemblyProviderURLs').value.split(/\r?\n/).map((s) => s.trim()).filter(Boolean)) {
      const split = line.indexOf('|')
      while (names.has('provider_' + index)) index++
      const name = split < 0 ? 'provider_' + index++ : line.slice(0, split).trim()
      const url = split < 0 ? line : line.slice(split + 1).trim()
      if (!name || names.has(name) || !/^https:\/\/[^\s/?#@]+(?:[/?#][^\s]*)?$/i.test(url)) {
        providerError = 'Проверьте имена и HTTPS-ссылки провайдеров'
        break
      }
      names.add(name)
      newProviders.push({ name, url, checkURL: $('assemblyProviderCheckURL').value.trim(),
        interval: Number($('assemblyProviderInterval').value) })
    }
    $('assemblyProviderStatus').textContent = providerError || (newProviders.length ? 'Новых провайдеров · ' + newProviders.length : '')
    $('assemblyProviderStatus').className = providerError ? 'error' : 'hint'
  }
  function refresh() {
    parseLinks()
    const selected = selectedParts(), picked = selectedNodes()
    const rawCatalog = {}
    for (const p of selected) {
      if (p.key === (x ? 'outbounds' : 'proxies') && Array.isArray(p.value))
        rawCatalog[p.key] = [...(rawCatalog[p.key] || []), ...p.value]
      if (x && p.key === 'routing' && p.value?.balancers)
        rawCatalog.routing = { balancers: [...(rawCatalog.routing?.balancers || []), ...p.value.balancers] }
      if (!x && p.key === 'proxy-groups' && Array.isArray(p.value))
        rawCatalog[p.key] = [...(rawCatalog[p.key] || []), ...p.value]
      if (!x && p.key === 'proxy-providers' && p.value && typeof p.value === 'object' && !Array.isArray(p.value))
        rawCatalog[p.key] = { ...rawCatalog[p.key], ...p.value }
    }
    const cat = ConfigAssembler.catalog(rawCatalog, c)
    parseProviders(cat.providers)
    const proxies = [...new Set([...cat.proxies, ...picked.map((n) => n.tag)])]
    const key = JSON.stringify(proxies)
    if (key !== memberKey) {
      memberKey = key
      for (const p of proxies) if (!seenMembers.has(p)) { seenMembers.add(p); members.add(p) }
      $('assemblyMembers').innerHTML = proxies.map((p, i) =>
        '<label class="checkRow"><input type="checkbox" data-member="' + i + '" ' +
        (members.has(p) ? 'checked' : '') + '><span>' + esc(p) + '</span></label>').join('') || '<small>Нет серверов</small>'
    }
    if (!x) {
      const providers = [...new Set([...cat.providers, ...newProviders.map((p) => p.name)])]
      const key = JSON.stringify(providers)
      if (key !== providerKey) {
        providerKey = key
        for (const p of providers) if (!seenProviders.has(p)) { seenProviders.add(p); providerMembers.add(p) }
        $('assemblyProviders').innerHTML = providers.map((p, i) =>
          '<label class="checkRow"><input type="checkbox" data-provider="' + i + '" ' +
          (providerMembers.has(p) ? 'checked' : '') + '><span>' + esc(p) + '</span></label>').join('') || '<small>Нет провайдеров</small>'
      }
    }
    const groupOn = $('assemblyGroup').checked
    $('assemblyGroupFields').hidden = !groupOn
    $('assemblyMarkFields').hidden = !$('assemblyMark').checked
    const strategy = $('assemblyGroupType').value
    $('assemblyProbeFields').hidden = !x && strategy === 'select'
    const groupName = $('assemblyGroupName').value.trim()
    if (x) {
      const backup = $('assemblyBackupTag')
      const options = [...new Set([...cat.targets.filter((t) => t.kind === 'proxy').map((t) => t.name), ...picked.map((n) => n.tag)])]
      const signature = JSON.stringify(options)
      if (backup.dataset.options !== signature) {
        const previous = backup.value
        backup.dataset.options = signature
        backup.innerHTML = '<option value="">По умолчанию Xray</option>' + options.map((n) =>
          '<option value="' + esc(n) + '">' + esc(n) + '</option>').join('')
        backup.value = options.includes(previous) ? previous : ''
      }
    }
    targets = [...cat.targets, ...picked.map((n) => ({ name: n.tag, kind: 'proxy' }))]
    if (!x) for (const n of ['DIRECT', 'REJECT', 'PASS']) targets.push({ name: n, kind: 'proxy' })
    if (groupOn && groupName) targets.push({ name: groupName, kind: 'group' })
    targets = targets.filter((t, i) => targets.findIndex((v) => v.name === t.name && v.kind === t.kind) === i)
    const select = $('assemblyTarget'), signature = JSON.stringify(targets)
    if (targetKey !== signature) {
      targetKey = signature
      const previous = select.selectedOptions[0]?.dataset.key
      const preferred = groupOn ? { name: groupName, kind: 'group' } :
        picked.length ? { name: picked[0].tag, kind: 'proxy' } : cat.targets.find((t) => cat.proxies.includes(t.name)) || targets[0]
      const choice = targetTouched && targets.some((t) => JSON.stringify(t) === previous) ? previous : JSON.stringify(preferred)
      select.innerHTML = targets.map((t, i) => '<option value="' + i + '" data-key="' + esc(JSON.stringify(t)) + '">' +
        esc(t.name + (t.kind === 'group' ? ' · группа' : '')) + '</option>').join('')
      const i = targets.findIndex((t) => JSON.stringify(t) === choice)
      select.selectedIndex = i >= 0 ? i : targets.length ? 0 : -1
    }
    try {
      if (parseError || providerError) throw Error(parseError || providerError)
      const version = (String(state.cores.xray || '').match(/\d+/g) || []).map(Number)
      const old = !version.length || version[0] < 26 ||
        (version[0] === 26 && (version[1] < 12 || (version[1] === 12 && version[2] < 22)))
      const format = x ? $('assemblyFormat').value : 'flat'
      const legacy = format === 'legacy' || (format === 'auto' && old)
      const domains = [...new Set($('assemblyDomains').value.split(/[\s,]+/).filter(Boolean))]
      const fallback = $('assemblyFallback').checked
      const group = groupOn ? {
        name: groupName, members: proxies.filter((p) => members.has(p)),
        type: strategy, ...(x ? { fallback: $('assemblyBackupTag').value } : {
          providers: [...new Set([...cat.providers, ...newProviders.map((p) => p.name)])].filter((p) => providerMembers.has(p)),
        }),
        url: $('assemblyURL').value.trim(), interval: Number($('assemblyInterval').value),
      } : null
      const root = ConfigAssembler.build({
        core: c, parts: selected, nodes: picked.map((n) => Feeds.convert(n, c)), providers: newProviders,
        legacy, mark: $('assemblyMark').checked ? Number($('assemblyMarkValue').value) : null, group,
        domains, target: targets[Number(select.value)], fallback,
      })
      if (!Object.keys(root).length) throw Error('Выберите секции или добавьте серверы')
      output = x ? JSON.stringify(root, null, 2) + '\n' : codecs.stringify(root)
      $('assemblyStatus').textContent = 'Готово · секций ' + selected.length + ' · новых серверов ' + picked.length
      $('assemblyStatus').className = 'hint'
    } catch (e) {
      output = ''
      $('assemblyStatus').textContent = e.message
      $('assemblyStatus').className = 'error'
    }
    if (previewText !== output) {
      previewText = output
      preview.setValue(output)
      preview.save()
    }
    $('submit').disabled = $('assemblyCopy').disabled = !output
    const checks = [...document.querySelectorAll('[data-part]')]
    $('assemblyAll').textContent = checks.length && checks.every((e) => e.checked) ? 'Снять выбор' : 'Выбрать все'
  }
  $('assemblyAll').onclick = () => {
    const checks = [...document.querySelectorAll('[data-part]')], on = !checks.every((e) => e.checked)
    checks.forEach((e) => { e.checked = on })
    refresh()
  }
  $('assemblyReveal').onclick = () => {
    const hidden = $('assemblyLinks').classList.toggle('conceal')
    $('assemblyReveal').textContent = hidden ? 'Показать' : 'Скрыть'
  }
  if (!x) $('assemblyProviderReveal').onclick = () => {
    const hidden = $('assemblyProviderURLs').classList.toggle('conceal')
    $('assemblyProviderReveal').textContent = hidden ? 'Показать ссылки' : 'Скрыть ссылки'
  }
  $('assemblyShow').onclick = () => {
    const expanded = $('assemblyPreview').classList.toggle('expanded')
    $('assemblyShow').textContent = expanded ? 'Свернуть' : 'Развернуть'
    $('assemblyShow').setAttribute('aria-expanded', String(expanded))
    preview.refresh()
  }
  $('assemblyCopy').onclick = async () => {
    try { await navigator.clipboard.writeText(output); toast('Конфиг скопирован') }
    catch {
      preview.focus()
      preview.setSelection({ line: 0, ch: 0 }, { line: preview.lastLine(), ch: Infinity })
      toast('Нажмите Ctrl+C')
    }
  }
  $('form').oninput = (e) => {
    if (e.target.id === 'assemblyTarget') targetTouched = true
    if (e.target.id === 'assemblyGroup') targetTouched = false
    if (e.target.dataset.member !== undefined) {
      const current = $('assemblyMembers').querySelectorAll('[data-member]')[Number(e.target.dataset.member)]
      const name = current?.parentElement.textContent
      if (name) e.target.checked ? members.add(name) : members.delete(name)
    }
    if (e.target.dataset.provider !== undefined) {
      const name = e.target.parentElement.textContent
      if (name) e.target.checked ? providerMembers.add(name) : providerMembers.delete(name)
    }
    refresh()
  }
  refresh()
}
