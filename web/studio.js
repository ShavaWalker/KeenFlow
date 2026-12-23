'use strict'
let routeDraft = null,
  lastImported = []
const pairDirty = () => !!routeDraft && routeDraft.text !== routeDraft.saved
const xray = () => core === 'xray'
const jsonEdit = (text, path, value) =>
  codecs.jsonc.applyEdits(
    text,
    codecs.jsonc.modify(text, path, value, { formattingOptions: { tabSize: 2, insertSpaces: true } }),
  )
const nodeName = (n) => (xray() ? n?.tag : n?.name)
const nodeType = (n) => (xray() ? n?.protocol : n?.type)
function yamlDoc(text) {
  const d = codecs.parseDocument(text)
  if (d.errors.length) throw Error('Проверьте синтаксис YAML')
  return d
}
function allNodes(text = draft) {
  const root = xray() ? parseJSON(text) : yamlDoc(text).toJS({ maxAliasCount: 50 })
  const list = xray() ? root?.outbounds : root?.proxies || []
  if (!Array.isArray(list)) throw Error('Выберите конфиг с массивом outbounds')
  return list
}
function extraNames() {
  if (xray()) return []
  const root = yamlDoc(draft).toJS({ maxAliasCount: 50 })
  return [
    'DIRECT',
    'REJECT',
    'REJECT-DROP',
    'PASS',
    'GLOBAL',
    ...(root['proxy-groups'] || []).map((g) => g.name),
  ]
}
function mountStudio() {
  const panel = $('studio')
  panel.innerHTML = `<section class="card importer">
 <div class="between"><div class="line"><span class="tint blue">${icon('link')}</span><h2>Обычные конфиги</h2></div>
 <div class="actions">${btn('feedShortcut', 'cloud-download', 'Подписки', 'small')}${btn('generator', 'sliders-horizontal', 'Генератор', 'small')}${btn('balance', 'split', 'Балансировщик', 'small')}</div></div>
 <div class="importSplit">
 <div class="pasteColumn"><div class="between"><b><label for="links">Ссылка, JSON или YAML</label></b><div class="actions">${btn('directUpload', 'upload', 'Из файла', 'link')}${ib('showLinks', 'eye', 'Показать или скрыть ссылки')}</div></div><input hidden type="file" id="directFile" accept=".txt,.json,.jsonc,.yaml,.yml,.conf,.list">
 <div class="pasteBox"><textarea id="links" class="conceal" rows="4" spellcheck="false" autocorrect="off" autocomplete="off" placeholder="vmess://…&#10;vless://…&#10;trojan://…&#10;ss://…"></textarea></div>
 <div class="between"><small>Ссылки по одной на строку</small><div class="actions">${state.demo ? btn('sample', '', 'Вставить пример', 'link') : ''}${ib('clearLinks', 'trash-2', 'Очистить')}</div></div></div>
 <div class="parseColumn"><div class="between"><b>Предпросмотр</b><span id="linkCount" class="muted"></span></div>
 <div id="parsed"></div><div class="between importFoot"><small id="importHint"></small>${btn('import', 'plus', 'Добавить в пул', 'primary', 'id="import" disabled')}</div></div></div></section>
 <div id="pairInfo"></div>`
  $('directFile').onchange = async (e) => {
    const upload = e.target.files[0],
      box = $('links')
    e.target.value = ''
    if (!upload) return
    if (upload.size > 1572864) return toast('Выберите конфиг до 1,5 МиБ', true)
    if (box.value.trim() && !confirm('Заменить содержимое поля импорта?')) return
    try {
      const data = await upload.text()
      if (box !== $('links')) return
      box.value = data
      box.classList.add('conceal')
      previewLinks()
    } catch {
      toast('Не удалось прочитать файл', true)
    }
  }
  $('links').oninput = previewLinks
  $('links').onpaste = () => $('links').classList.add('conceal')
  $('links').addEventListener('keydown', (e) => {
    if (e.ctrlKey && e.key === 'Enter' && !$('import').disabled) {
      e.preventDefault()
      importLinks()
    }
  })
  previewLinks()
}
const demoLinks = () =>
  ['Amsterdam', 'Berlin', 'Helsinki']
    .map(
      (name, i) =>
        `vless://00000000-0000-4000-8000-00000000000${i + 1}@${['ams', 'ber', 'hel'][i]}.example.org:443?encryption=none&security=tls&sni=${['ams', 'ber', 'hel'][i]}.example.org&type=${['xhttp&mode=auto&path=%2Fapi%2F', 'ws&path=%2Fstream', 'tcp'][i]}#${name}`,
    )
    .join('\n')
function lines() {
  if (!$('links')) return []
  return $('links')
    .value.split(/\r?\n/)
    .map((x) => x.trim())
    .filter(Boolean)
}
function parseDirectLink(line) {
  if (/^https:\/\//i.test(line)) throw Error('Для ссылки провайдера откройте «Подписки»')
  if (/^(?:.*?[|=]\s*)?vless\\?:/i.test(line)) return { ...VLESS.parse(line, core), kind: 'vless' }
  try {
    return Feeds.fromLink(line, core)
  } catch (e) {
    if (
      e instanceof SyntaxError ||
      e instanceof TypeError ||
      e instanceof URIError ||
      e instanceof DOMException
    )
      throw Error('Неверный формат ссылки')
    throw e
  }
}
let configRows = null
function previewLinks() {
  const input = $('links').value.trim(),
    list = $('parsed')
  $('import').disabled = true
  $('linkCount').textContent = ''
  $('importHint').textContent = ''
  configRows = null
  let skipped = 0
  if (
    /^[\[{]|^---|^(?:proxies|outbounds|server|protocol|type|name):/m.test(input) ||
    /^[A-Za-z0-9_+\/=\s-]{40,}$/.test(input)
  ) {
    try {
      const parsed = Feeds.parse(input, core)
      configRows = parsed.nodes
      skipped = parsed.errors.length
    } catch (e) {
      list.innerHTML =
        '<span class="error">' + esc(e.message.replace(/подписк[аиу]/gi, 'конфиг')) + '</span>'
      return
    }
  }
  const rows = configRows || lines()
  $('linkCount').textContent = rows.length ? rows.length + ' шт.' : ''
  if (!rows.length) $('links').classList.add('conceal')
  $('importHint').textContent = 'Разбор выполняется в браузере'
  if (!rows.length) {
    list.innerHTML = `<div class="pasteEmpty">${icon('layers', 23)}<span>Здесь появятся адреса, теги и транспорт</span></div>`
    return
  }
  if (rows.length > 100) {
    list.innerHTML = '<span class="error">За один раз можно добавить до 100 ссылок</span>'
    return
  }
  let failures = 0
  list.innerHTML = rows
    .map((line, i) => {
      try {
        const n = configRows ? line : parseDirectLink(line)
        return `<div class="parsedRow"><div class="nodePreview"><input aria-label="Тег сервера ${i + 1}" class="parsedTag" value="${esc(n.tag)}"><div class="clip"><b>${esc(n.address)}:${n.port}</b><div>${esc(kindLabel(n.kind))} · ${esc(n.net.toUpperCase())} · ${esc(n.sec.toUpperCase())}</div></div>${!configRows && n.kind === 'vless' ? ib('editLink:' + i, 'pencil', 'Параметры ссылки') : '<span></span>'}${configRows ? '<input type="checkbox" aria-label="Добавить сервер" class="configPick" checked>' : ib('dropLink:' + i, 'x', 'Убрать строку')}</div>${n.warnings.map((w) => '<small class="orange">' + esc(w) + '</small>').join('')}<details><summary>Параметры</summary><div class="parsedParams">${Object.entries(
          n.kind === 'vless'
            ? { UUID: n.uuid.slice(0, 4) + '••••' + n.uuid.slice(-4), ...n.params }
            : {
                Протокол: kindLabel(n.kind),
                Транспорт: n.net,
                Защита: n.sec,
                ...(n.kind === 'vmess'
                  ? { Шифр: n.cipher, UUID: n.uuid.slice(0, 4) + '••••' + n.uuid.slice(-4) }
                  : {}),
                ...(n.params?.path ? { Путь: n.params.path } : {}),
                ...(n.params?.host ? { Host: n.params.host } : {}),
              },
        )
          .map(
            ([k, v]) =>
              `<span>${esc(k)}</span><code>${esc(['pbk', 'sid', 'spx', 'pqv', 'extra', 'encryption'].includes(k) && v !== 'none' ? '••••' : v)}</code>`,
          )
          .join('')}</div></details></div>`
      } catch (e) {
        failures++
        return `<div class="between"><span class="error">Строка ${i + 1}. ${esc(e.message)}</span>${ib('dropLink:' + i, 'x', 'Убрать строку')}</div>`
      }
    })
    .join('')
  if (skipped)
    list.insertAdjacentHTML(
      'afterbegin',
      '<small class="orange">Пропущено несовместимых записей · ' + skipped + '</small>',
    )
  if (!failures) {
    for (const tag of list.querySelectorAll('input')) tag.oninput = inspectTags
    inspectTags()
  } else $('importHint').textContent = 'Исправьте строки с ошибками'
}
function readProposals() {
  const old = allNodes(),
    reserved = extraNames(),
    used = new Set()
  const fields = [...document.querySelectorAll('.parsedTag')]
  const picks = [...document.querySelectorAll('.configPick')]
  return (configRows || lines())
    .map((line, i) => {
      if (configRows && !picks[i]?.checked) return null
      const node = configRows ? { ...line } : parseDirectLink(line)
      node.tag = fields[i].value.trim()
      if (
        !node.tag ||
        node.tag.length > 150 ||
        /[\r\n\x00-\x1f]/.test(node.tag) ||
        (!xray() && node.tag.includes(','))
      )
        throw Error('Проверьте тег в строке ' + (i + 1))
      if (used.has(node.tag)) throw Error('Тег «' + node.tag + '» повторяется')
      used.add(node.tag)
      const idx = old.findIndex((o) => nodeName(o) === node.tag)
      if (
        reserved.includes(node.tag) ||
        (idx >= 0 && nodeType(old[idx]) !== (xray() && node.kind === 'ss' ? 'shadowsocks' : node.kind))
      )
        throw Error('Имя «' + node.tag + '» уже занято. Измените тег')
      return { node, idx }
    })
    .filter(Boolean)
}
function inspectTags() {
  try {
    const patch = readProposals(),
      same = patch.filter((n) => n.idx >= 0).length
    if (!patch.length) throw Error('Отметьте хотя бы один сервер')
    $('import').disabled = false
    $('importHint').innerHTML =
      btn('converted', 'file-code-2', xray() ? 'Посмотреть JSON' : 'Посмотреть YAML', 'link') +
      (same ? '<br>Совпадений по тегу · ' + same : '')
    $('import').innerHTML =
      icon(same ? 'replace' : 'plus', 16) +
      (same ? 'Обновить' : patch.length === 1 ? 'Добавить сервер' : 'Добавить в пул')
  } catch (e) {
    $('import').disabled = true
    $('importHint').textContent = e.message
  }
}
function importLinks() {
  const patch = readProposals(),
    repl = patch.filter((r) => r.idx >= 0).map((r) => r.node.tag)
  function apply() {
    let next = draft
    if (xray()) {
      for (const { node, idx } of patch)
        next = jsonEdit(next, ['outbounds', idx], Feeds.convert(node, core))
      parseJSON(next)
    } else {
      const doc = yamlDoc(next)
      if (!doc.get('proxies')) doc.set('proxies', doc.createNode([]))
      const list = doc.get('proxies')
      for (const { node, idx } of patch) {
        const value = doc.createNode(Feeds.convert(node, core))
        if (idx === -1) list.add(value)
        else list.items[idx] = value
      }
      next = doc.toString({ lineWidth: 0 })
      yamlDoc(next)
    }
    draft = next
    group = 'proxies'
    lastImported = patch.map((r) => r.node.tag)
    $('links').value = ''
    previewLinks()
    showList()
    $('result').hidden = true
    toast('Добавлено в черновик · ' + patch.length + '. Настройте балансировщик или сохраните файл.')
  }
  if (repl.length)
    dialog(
      'Заменить серверы?',
      `<p>Полностью заменить записи с тегами <b>${esc(repl.join(', '))}</b> параметрами из ссылок? Индивидуальные настройки этих записей будут удалены из черновика. Остальные серверы сохранятся.</p>`,
      'Заменить',
      apply,
      true,
    )
  else apply()
}
function vField(key, label, value = '', attrs = '') {
  return `<label>${esc(label)}<input id="v_${key}" spellcheck="false" autocomplete="off" value="${esc(value)}" ${attrs}></label>`
}
function optionsHTML(entries, selected) {
  return entries
    .map((ent) => {
      const [key, label] = Array.isArray(ent) ? ent : [ent, ent]
      return `<option value="${esc(key)}" ${key === selected ? 'selected' : ''}>${esc(label)}</option>`
    })
    .join('')
}
function generator(idx = -1, existing = null) {
  if ($('links')?.value.trim() && configRows)
    throw Error('Сначала добавьте серверы из файла или очистите поле')
  const row = lines()[idx],
    n =
      existing ||
      (row
        ? VLESS.parse(row, core)
        : {
            address: '',
            tag: '',
            uuid: '',
            port: 443,
            params: { type: 'xhttp', security: 'reality', fp: 'chrome', path: '/' },
          })
  if (row && !existing) n.tag = document.querySelectorAll('.parsedTag')[idx]?.value || n.tag
  let protocol = existing?.kind || 'vless'
  const p = n.params || {}
  const field = (k, l, attrs = '') => vField(k, l, p[k], attrs)
  const select = (k, l, choices, value = p[k]) =>
    `<label>${l}<select id="v_${k}">${optionsHTML(choices, value)}</select></label>`
  const genericField = (k, l, value = '', attrs = '') => vField(k, l, value, attrs)
  dialog(
    'Генератор подключения',
    `<div class="wideForm"><label>Протокол<select id="g_protocol">${optionsHTML([
      ['vless', 'VLESS'],
      ['vmess', 'VMess'],
      ['trojan', 'Trojan'],
      ['ss', 'Shadowsocks'],
    ], protocol)}</select></label><div id="generatorFields"></div>
 <section><h3>Результат для ${esc(names[core])}</h3>
 <label>Готовая ссылка<textarea id="built" class="conceal" readonly rows="3" spellcheck="false"></textarea></label>
 <div class="between">${btn('revealBuilt', 'eye', 'Показать ссылку', 'small')}${btn('copyBuilt', 'copy', 'Скопировать ссылку', 'small')}</div>
 <label>Конфигурация<textarea id="configBuilt" readonly rows="7" spellcheck="false"></textarea></label>
 <div id="v_status" class="hint"></div></section></div>`,
    'Вставить в поле',
    () => {
      const text = build(true)
      if (!text) throw Error('Исправьте параметры подключения')
      const rows = normalizedLines()
      if (idx < 0) rows.push(text)
      else rows[idx] = text
      $('links').value = rows.join('\n')
      previewLinks()
    },
  )
  const clean = (o) => Object.fromEntries(Object.entries(o).filter(([, v]) => v !== undefined && v !== ''))
  const b64 = (text) => btoa(String.fromCharCode(...new TextEncoder().encode(text)))
  const read = (key) => $('v_' + key)?.value.trim() || ''
  function renderFields() {
    protocol = $('g_protocol').value
    const common = `<section><h3>Сервер</h3><div class="fields">${genericField('address', 'Адрес', n.address, 'placeholder="server.example.org" required')}${genericField('port', 'Порт', n.port || 443, 'type="number" min="1" max="65535" required')}</div>${genericField('tag', 'Тег', n.tag, 'placeholder="По умолчанию адрес сервера"')}</section>`
    if (protocol === 'vless') {
      $('generatorFields').innerHTML = `<div class="splitForm">${common}<section><h3>Учётные данные</h3>${genericField('uuid', 'UUID', n.uuid, 'type="password" required')}</section></div><div class="splitForm"><section><h3>Транспорт</h3><div class="fields">${select('type', 'Транспорт', ['xhttp', 'tcp', 'ws', 'grpc', 'httpupgrade'])}${select('security', 'Защита', ['reality', 'tls', 'none'])}</div><div id="v_transport" class="fields">${field('path', 'Путь') + field('host', 'Host') + field('mode', 'Режим') + field('serviceName', 'Сервис gRPC') + field('authority', 'Authority')}</div></section><section><h3>Параметры соединения</h3><div class="fields">${field('sni', 'SNI') + field('fp', 'Fingerprint') + field('flow', 'Flow') + field('alpn', 'ALPN') + field('sid', 'Reality SID') + field('spx', 'Reality SPX')}</div>${field('pbk', 'Публичный ключ Reality')}</section></div>`
    } else if (protocol === 'vmess') {
      $('generatorFields').innerHTML = `<div class="splitForm">${common}<section><h3>Учётные данные</h3>${genericField('uuid', 'UUID', '', 'type="password" required')}</section></div><div class="splitForm"><section><h3>Транспорт</h3><div class="fields">${select('type', 'Транспорт', ['tcp', 'ws', 'grpc'])}${select('security', 'TLS', ['none', 'tls'])}</div>${genericField('path', 'Путь', '/')}${genericField('host', 'Host')}</section><section><h3>Параметры TLS</h3>${genericField('sni', 'SNI')}${genericField('fp', 'Fingerprint', 'chrome')}</section></div>`
    } else if (protocol === 'trojan') {
      $('generatorFields').innerHTML = `<div class="splitForm">${common}<section><h3>Учётные данные</h3>${genericField('password', 'Пароль', '', 'type="password" required')}</section></div><div class="splitForm"><section><h3>Транспорт</h3><div class="fields">${select('type', 'Транспорт', ['tcp', 'ws', 'grpc'])}${select('security', 'Защита', ['tls', 'none'])}</div>${genericField('path', 'Путь', '/')}${genericField('host', 'Host')}</section><section><h3>Параметры TLS</h3>${genericField('sni', 'SNI')}${genericField('fp', 'Fingerprint', 'chrome')}</section></div>`
    } else {
      $('generatorFields').innerHTML = `<div class="splitForm">${common}<section><h3>Учётные данные</h3>${genericField('password', 'Пароль', '', 'type="password" required')}</section></div><section><h3>Шифрование</h3>${select('method', 'Метод', ['aes-128-gcm', 'aes-256-gcm', 'chacha20-ietf-poly1305', '2022-blake3-aes-128-gcm', '2022-blake3-aes-256-gcm', '2022-blake3-chacha20-poly1305'], 'aes-256-gcm')}</section>`
    }
    build()
  }
  function build() {
    try {
      const addr = read('address'), port = read('port'), tag = read('tag')
      if (!addr || /[\s\\@/?#]/.test(addr)) throw Error('Укажите адрес сервера без протокола')
      if (!Number.isInteger(+port) || +port < 1 || +port > 65535) throw Error('Укажите корректный порт')
      let text
      if (protocol === 'vless') {
        const net = read('type'), sec = read('security'), params = { ...p, type: net, security: sec, encryption: p.encryption || 'none' }
        const visibility = { sni: sec !== 'none', fp: sec !== 'none', flow: net === 'tcp', alpn: sec === 'tls', pbk: sec === 'reality', sid: sec === 'reality', spx: sec === 'reality', path: ['ws', 'xhttp', 'httpupgrade'].includes(net), host: ['ws', 'xhttp', 'httpupgrade'].includes(net), mode: ['xhttp', 'grpc'].includes(net), serviceName: net === 'grpc', authority: net === 'grpc' }
        for (const [k, visible] of Object.entries(visibility)) { $('v_' + k).parentNode.hidden = !visible; if (visible) params[k] = read(k); else delete params[k] }
        text = VLESS.uri({ address: addr, port, tag, uuid: read('uuid'), params })
      } else if (protocol === 'vmess') {
        const net = read('type'), sec = read('security')
        text = 'vmess://' + b64(JSON.stringify(clean({ v: '2', ps: tag, add: addr, port: String(port), id: read('uuid'), aid: '0', scy: 'auto', net, type: 'none', host: read('host'), path: read('path') || '/', tls: sec === 'tls' ? 'tls' : 'none', sni: read('sni') })))
      } else if (protocol === 'trojan') {
        const q = new URLSearchParams(clean({ security: read('security'), type: read('type'), sni: read('sni'), path: read('path'), host: read('host') }))
        text = 'trojan://' + encodeURIComponent(read('password')) + '@' + addr + ':' + port + '?' + q.toString() + (tag ? '#' + encodeURIComponent(tag) : '')
      } else {
        const method = read('method'), account = b64(method + ':' + read('password'))
        text = 'ss://' + account + '@' + addr + ':' + port + (tag ? '#' + encodeURIComponent(tag) : '')
      }
      const check = Feeds.fromLink(text, core), converted = Feeds.convert(check, core)
      $('built').value = text
      $('configBuilt').value = core === 'xray' ? JSON.stringify(converted, null, 2) : codecs.stringify({ proxies: [converted] })
      $('v_status').textContent = check.warnings?.join(' · ') || 'Конфигурация проверена и готова'
      return text
    } catch (e) {
      $('built').value = ''
      $('configBuilt').value = ''
      $('v_status').textContent = e.message
      return ''
    }
  }
  $('form').oninput = build
  $('form').onchange = (e) => { if (e.target.id === 'g_protocol') renderFields(); else build() }
  renderFields()
}
function normalizedLinesForSwitch() {
  if (configRows || !$('links')?.value.trim() || $('import').disabled) return $('links')?.value || ''
  return normalizedLines().join('\n')
}
function normalizedLines() {
  const fields = [...document.querySelectorAll('.parsedTag')]
  let i = 0
  return lines().map((line) => {
    try {
      const n = parseDirectLink(line),
        tag = fields[i++]?.value.trim()
      return tag && tag !== n.tag
        ? tag + ' | ' + line.replace(/^.*?[|=]\s*(?=(?:vless|trojan|vmess|ss)\\?:)/i, '')
        : line
    } catch {
      return line
    }
  })
}
function syncStudio() {
  if (!$('pairInfo')) return
  let note = ''
  if (pairDirty())
    note = `<b>Маршрутизация · ${esc(routeDraft.file)}</b>${btn('viewRoute', 'eye', 'Проверить изменения', 'small')}`
  else if (isDirty()) note = '<b>Черновик готов. Сохраните изменения для записи.</b>'
  if (pendingLinks.trim())
    note += '<small>В разделе «Обычные конфиги» остались не добавленные в черновик данные.</small>'
  $('pairInfo').innerHTML =
    note || lastImported.length || pendingLinks.trim()
      ? `<div class="studioNote">${icon('layers')}${note}${page === 'nodes' && lastImported.length === 1 ? btn('bindDirect', 'route', 'Назначить правила', 'small') : ''}${lastImported.length ? btn('balance', 'split', 'Настроить пул', 'small') : ''}</div>`
      : ''
  if (lines().length) previewLinks()
}
async function studioAction(a, arg) {
  switch (a) {
    case 'directUpload':
      $('directFile').click()
      break
    case 'sample':
      if (state.demo) {
        $('links').value = demoLinks()
        $('links').classList.remove('conceal')
        previewLinks()
      }
      break
    case 'converted': {
      const nodes = readProposals().map((row) => Feeds.convert(row.node, core))
      const text = xray()
        ? JSON.stringify({ outbounds: nodes }, null, 2)
        : codecs.stringify({ proxies: nodes })
      dialog(
        'Конфигурация · ' + names[core],
        '<p class="hint">Фрагмент содержит данные подключения.</p><pre>' + esc(text) + '</pre>',
        'Скачать',
        () => download(xray() ? 'outbounds.json' : 'proxies.yaml', text),
      )
      break
    }
    case 'clearLinks':
      $('links').value = ''
      previewLinks()
      break
    case 'showLinks':
      $('links').classList.toggle('conceal')
      break
    case 'dropLink':
      $('links').value = normalizedLines()
        .filter((l, i) => i !== +arg)
        .join('\n')
      previewLinks()
      break
    case 'editLink':
      generator(+arg)
      break
    case 'generator':
      generator()
      break
    case 'cloneVless':
      generator(-1, VLESS.fromProxy(items[+arg], core))
      break
    case 'revealBuilt': {
      const hidden = $('built').classList.toggle('conceal')
      $('v_uuid').type = hidden ? 'password' : 'text'
      document.querySelector('[data-action="revealBuilt"]').textContent = hidden ? 'Показать' : 'Скрыть'
      break
    }
    case 'copyBuilt': {
      const v = $('built')
      if (!v.value) return
      try {
        await navigator.clipboard.writeText(v.value)
        $('v_status').textContent = 'Скопировано'
      } catch {
        v.focus()
        v.select()
        $('v_status').textContent = 'Нажмите Ctrl+C'
      }
      break
    }
    case 'import':
      importLinks()
      break
    case 'bindDirect': {
      const tag = lastImported[0],
        node = allNodes().find((n) => nodeName(n) === tag)
      if (!node) throw Error('Сервер уже изменён. Проверьте конфигурацию.')
      const s = node.settings?.vnext?.[0] || node.settings?.servers?.[0] || node.settings || node
      await useFeedServer(
        { tag, address: s.address || s.server, port: Number(s.port), warnings: [] },
        { text: draft, names: [tag], notice: '' },
      )
      break
    }
    case 'balance':
      await balancer()
      break
    case 'viewRoute':
      dialog(routeDraft.file, '<pre>' + esc(routeDraft.text) + '</pre>')
      break
    default:
      await xrayAction(a, arg)
  }
}
