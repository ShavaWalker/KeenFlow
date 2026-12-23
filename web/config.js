'use strict'
let saved = '',
  draft = '',
  revision = '',
  editor = null,
  core = '',
  file = '',
  files = {},
  copies = [],
  group = 'proxies',
  items = [],
  pathKeys = [],
  editCore = '',
  busy = false
let pendingLinks = ''
function canSwitchSource(to) {
  return (
    !busy &&
    page !== to &&
    isServers() &&
    ['nodes', 'subscriptions'].includes(to) &&
    !!file &&
    !!$('studio')
  )
}
async function switchSource(to) {
  const token = ++renderID
  if ($('links')) pendingLinks = normalizedLinesForSwitch()
  page = to
  document.title = pages[page] + ' · KeenFlow'
  chromeUI()
  $('view').querySelector('.pageHead').outerHTML = toolbar()
  $('view').querySelector('.edit').classList.remove('subEditor')
  group = 'proxies'
  if (page === 'subscriptions') {
    try {
      await mountSubscriptions(token)
    } catch (e) {
      if (renderID === token)
        $('studio').innerHTML =
          empty('Не удалось открыть список', e.message) + '<div id="pairInfo"></div>'
    }
  } else {
    mountStudio()
    $('links').value = pendingLinks
    pendingLinks = ''
  }
  if (token === renderID) showList()
}
const isDirty = () => !!file && (draft !== saved || pairDirty())
const canLeave = () =>
  !busy &&
  (!(isDirty() || pendingLinks.trim() || $('links')?.value.trim()) ||
    confirm('Уйти без сохранения изменений?'))
function resetEdit() {
  pendingLinks = ''
  configRows = null
  routeDraft = null
  lastImported = []
  saved = draft = revision = file = ''
  editor = null
  items = []
  group = 'proxies'
}
const target = () => ({ core, file })
const isServers = () => page === 'nodes' || page === 'subscriptions'
const isList = () => page === 'rules' || isServers()
const readOnly = () => core === 'mihomo' && file !== 'config.yaml'
function notifyDirty() {
  if (page === 'xray' && isDirty()) {
    document.querySelectorAll('.xrConnection').forEach((row) => {
      row.classList.remove('xrApplied', 'xrPending')
      row.querySelector('.xrConnectionStatus').textContent = 'Черновик изменён · не применён'
      row.querySelector('button').disabled = true
    })
  }
  if (!$('dirty')) return
  $('dirty').textContent = readOnly() ? 'Только просмотр' : isDirty() ? 'Не сохранено' : 'Сохранено'
  $('dirty').className = isDirty() ? 'orange' : 'muted'
  $('save').disabled = !isDirty() || readOnly() || busy
  $('validate').disabled = readOnly() || busy
  if (page === 'subscriptions') {
    $('validate').hidden = !isDirty()
    $('save').hidden = !isDirty()
    $('view').querySelector('[data-action="feedNew"]')?.classList.toggle('primary', !isDirty())
    document.querySelector('#view .edit')?.classList.toggle('subEditor', !isDirty())
  }
}
const dirPath = (c) => (c === 'xray' ? '/opt/etc/xray/configs/' : '/opt/etc/mihomo/')
const coreTabs = () =>
  `<div class="seg coreTabs">${['xray', 'mihomo'].map((c) => btn('core:' + c, '', names[c], c === core ? 'chosen' : '')).join('')}</div>`
function pickFile() {
  if (core === 'mihomo') return files[core].includes('config.yaml') ? 'config.yaml' : files[core][0]
  return files[core].find((f) => f.includes(isServers() ? 'outbounds' : 'routing')) || files[core][0]
}
function toolbar() {
  const switcher = isList() ? coreTabs() : ''
  return head(
    pages[page] + (isList() ? '' : ' · ' + (core === 'xray' ? 'JSON' : 'YAML')),
    (page === 'mihomo' ? btn('mihomoLive', 'activity', 'Живые подключения', 'small') : '') +
      (['xray', 'mihomo'].includes(page) ? btn('assemble', 'layers', 'Генератор конфига', 'small') : '') +
      (!isList() ? btn('showDiff', 'replace', 'Сравнить', 'small') : '') +
      (page === 'subscriptions'
      ? btn('go:nodes', 'file-code-2', 'Обычные конфиги', '', 'id="directConfigs"') +
        btn('feedNew', 'plus', 'Добавить подписку', 'primary')
      : '') +
      btn('validate', 'shield-check', 'Проверить', '', 'id="validate"') +
      btn('save', 'save', state.trial ? 'Сохранить копию' : 'Сохранить', 'primary', 'id="save"'),
    switcher,
  )
}
async function configView(token) {
  $('view').innerHTML = empty('Загрузка…')
  try {
    files = await api('files')
    if (token !== renderID) return
    if (page === 'backups') {
      await showCopies(token)
      return
    }
    core = isList()
      ? editCore || (['xray', 'mihomo'].includes(state.active) ? state.active : state.selected)
      : page
    if (!files[core].length) {
      $('view').innerHTML =
        head(
          pages[page],
          isList()
            ? btn('core:' + (core === 'xray' ? 'mihomo' : 'xray'), 'arrow-left-right', 'Сменить ядро')
            : ['xray', 'mihomo'].includes(page) ? btn('assemble', 'layers', 'Генератор конфига') : '',
          isList() ? coreTabs() : '',
        ) +
        `<div class="card">${empty('Нет файлов ' + names[core], 'Проверьте каталог ' + dirPath(core))}</div>`
      return
    }
    await openFile(pickFile(), token)
  } catch (e) {
    if (token === renderID) $('view').innerHTML = empty('Не удалось открыть раздел', e.message)
  }
}
async function openFile(name, token = ++renderID) {
  const r = await api('read', { core, file: name })
  if (token !== renderID) return
  file = name
  pendingLinks = ''
  routeDraft = null
  lastImported = []
  revision = r.revision
  saved = draft = r.text
  editor = null
  const options = files[core]
    .filter((f) => !isList() || core === 'xray' || f.endsWith('.yaml') || f.endsWith('.yml'))
    .map((f) => `<option ${f === file ? 'selected' : ''}>${esc(f)}</option>`)
    .join('')
  $('view').innerHTML =
    toolbar() +
    (isServers() ? '<div id="studio"></div>' : '') +
    `<section class="card edit"><div class="editBar between">
 <div class="actions"><select id="choose" aria-label="Файл">${options}</select><small id="dirty"></small></div>
 <div class="actions">${!isList() ? ib('find', 'search', 'Найти в файле') + ib('undo', 'rotate-ccw', 'Отменить правку') + ib('upload', 'upload', 'Загрузить с компьютера', readOnly() ? 'disabled' : '') : ''}${ib('download', 'download', 'Скачать файл')}${ib('snapshot', 'database-backup', 'Создать копию сохранённого файла')}</div></div>
 <div id="findbar" hidden><label class="search">${icon('search')}<input id="findInput" placeholder="Поиск по тексту"></label>${ib('next', 'arrow-down', 'Найти далее')}${ib('find', 'x', 'Закрыть')}</div>
 <div id="content"></div><div class="foot between"><span>${state.trial ? 'Пробная копия · ' : ''}${dirPath(core) + esc(file)}</span><span id="position"></span></div></section>
 <div class="note">${icon('info', 17)}<span>${state.trial ? 'Проверяем синтаксис временных копий. Рабочие файлы на роутере не меняются.' : state.demo ? 'Деморежим проверяет синтаксис. Все изменения остаются в тестовой папке.' : 'Перед записью панель проверит конфигурацию ядром и создаст резервную копию. Для применения перезапустите XKeen в разделе «Обзор».'}</span></div>
 <div id="result" hidden></div><input hidden type="file" id="upload" accept=".json,.yaml,.yml">`
  $('choose').onchange = async (e) => {
    const next = e.target.value
    e.target.value = file
    if (!canLeave()) return
    try {
      await openFile(next)
    } catch (e) {
      toast(e.message, true)
    }
  }
  if (!readOnly()) {
    if (page === 'subscriptions') await mountSubscriptions(token)
    else if (isServers()) mountStudio()
  }
  if (token !== renderID) return
  if (isList() && !readOnly()) showList()
  else {
    $('content').innerHTML = '<textarea id="code" aria-label="Конфигурация"></textarea>'
    $('code').value = draft
    editor = CodeMirror.fromTextArea($('code'), {
      mode: core === 'xray' ? { name: 'javascript', json: true } : 'yaml',
      theme: 'keen',
      lineNumbers: true,
      lineWrapping: true,
      tabSize: 2,
      indentUnit: 2,
      matchBrackets: true,
      readOnly: readOnly(),
      extraKeys: {
        'Ctrl-S': () => configAction('save'),
        'Cmd-S': () => configAction('save'),
        'Ctrl-F': () => showFind(true),
        'Cmd-F': () => showFind(true),
        Tab: (cm) => (cm.somethingSelected() ? cm.indentSelection('add') : cm.replaceSelection('  ')),
      },
    })
    editor.on('changes', (cm) => {
      if (cm !== editor) return
      draft = cm.getValue()
      notifyDirty()
      $('result').hidden = true
    })
    editor.on('cursorActivity', (cm) => {
      if (cm === editor) {
        const c = cm.getCursor()
        $('position').textContent = `Строка ${c.line + 1}, столбец ${c.ch + 1}`
      }
    })
    $('upload').onchange = async (e) => {
      const f = e.target.files[0]
      if (!f) return
      if (f.size > 2 * 1024 * 1024) {
        toast('Файл больше 2 МиБ', true)
        return
      }
      const input = await f.text()
      if (editor && token === renderID && canLeave()) {
        editor.setValue(input)
        toast('Файл загружен в редактор. Проверьте и сохраните его.')
      }
      e.target.value = ''
    }
    $('findInput').onkeydown = (ev) => {
      if (ev.key === 'Enter') findNext()
      if (ev.key === 'Escape') showFind(false)
    }
  }
  if (page === 'xray') await mountXray(token)
  notifyDirty()
}
function showFind(show) {
  $('findbar').hidden = !show
  if (show) $('findInput').focus()
  else editor.focus()
}
function findNext() {
  const val = $('findInput').value
  if (!val) return
  let cursor = editor.getSearchCursor(val, editor.getCursor('to'), true)
  if (!cursor.findNext()) {
    cursor = editor.getSearchCursor(val, { line: 0, ch: 0 }, true)
    if (!cursor.findNext()) return toast('Совпадений нет')
  }
  editor.setSelection(cursor.from(), cursor.to())
  editor.scrollIntoView(cursor.from(), 80)
}
function listPath() {
  return core === 'xray'
    ? page === 'rules'
      ? ['routing', 'rules']
      : ['outbounds']
    : [page === 'rules' ? 'rules' : group]
}
const providers = () => isServers() && core === 'mihomo' && group === 'proxy-providers'
function parseJSON(text) {
  const errors = []
  const obj = codecs.jsonc.parse(text, errors, { allowTrailingComma: true })
  if (errors.length) throw Error('Проверьте JSON в редакторе')
  return obj
}
function parseItems(text) {
  if (core === 'xray') return pathKeys.reduce((x, k) => x?.[k], parseJSON(text))
  const doc = codecs.parseDocument(text)
  if (doc.errors.length) throw Error(doc.errors[0].message)
  const part = doc.toJS({ maxAliasCount: 50 })?.[pathKeys[0]]
  if (providers()) {
    if (part != null && (typeof part !== 'object' || Array.isArray(part)))
      throw Error('Ожидается словарь поставщиков')
    return Object.entries(part || {}).map(([name, value]) => ({ name, value }))
  }
  return part
}
function describe(item) {
  if (providers())
    return [
      item.name,
      item.value?.interval ? 'Обновление каждые ' + item.value.interval + ' с' : 'По настройкам ядра',
      item.value?.type || '—',
    ]
  if (typeof item === 'string') {
    let bits = item.split(',')
    return [bits[0], bits.slice(1, -1).join(', ') || 'Все адреса', bits.at(-1)]
  }
  if (!item || typeof item !== 'object') return ['—', '—', '—']
  if (page === 'rules') {
    const dest = item.outboundTag || item.balancerTag || '—'
    const keys = Object.keys(item).filter(
      (k) => !['type', 'outboundTag', 'balancerTag', 'ruleTag'].includes(k),
    )
    return [
      keys.join(' + ') || 'Правило',
      keys.map((k) => [item[k]].flat().join(', ')).join(' · '),
      dest,
    ]
  }
  const server = item.settings?.vnext?.[0] || item.settings?.servers?.[0] || item
  return [
    item.name || item.tag || 'Без имени',
    server.address || server.server
      ? `${server.address || server.server}:${server.port || '—'}`
      : item.proxies?.join(', ') || 'Локально',
    item.protocol || item.type || '—',
  ]
}
function showList() {
  pathKeys = listPath()
  let error = ''
  try {
    items = parseItems(draft)
    if (!Array.isArray(items))
      throw Error(
        'В файле нет списка ' +
          pathKeys.join('.') +
          '. Выберите другой файл или добавьте список в редакторе ' +
          names[core] +
          '.',
      )
  } catch (e) {
    items = []
    error = e.message
  }
  const groups =
    isServers() && core === 'mihomo'
      ? `<div class="seg">${[
          ['proxies', 'Узлы'],
          ['proxy-groups', 'Группы'],
          ['proxy-providers', 'Провайдеры'],
        ]
          .map(([key, title]) => btn('group:' + key, '', title, group === key ? 'chosen' : ''))
          .join('')}</div>`
      : ''
  $('content').innerHTML =
    `<div class="between listBar"><div class="actions">${groups}<small>${pathKeys.join('.')} · ${items.length}</small></div><div class="actions">${btn('discard', 'rotate-ccw', 'Сбросить', 'small', isDirty() ? '' : 'disabled')}${btn('new', 'plus', 'Добавить', 'small', error || readOnly() ? 'disabled' : '')}</div></div>` +
    (error
      ? empty('Список недоступен', error)
      : items.length
        ? items
            .map((item, i) => {
              const [name, desc, out] = describe(item)
              return `<div class="item"><small>${i + 1}</small><div class="clip"><b>${esc(name)}</b><div title="${esc(desc)}">${esc(desc)}</div></div><span class="tag">${esc(out)}</span><div class="rowActions">${ib('up:' + i, 'arrow-up', 'Выше', !i ? 'disabled' : '')}${ib('down:' + i, 'arrow-down', 'Ниже', i === items.length - 1 ? 'disabled' : '')}${ib('edit:' + i, 'pencil', 'Изменить')}${ib('delete:' + i, 'trash-2', 'Удалить')}</div></div>`
            })
            .join('')
        : empty('Список пуст'))
  if (providers()) {
    document
      .querySelectorAll('.item [data-action^="up:"],.item [data-action^="down:"]')
      .forEach((b) => b.remove())
    $('content').insertAdjacentHTML(
      'beforeend',
      '<p class="hint providerNote">Загрузка подписок выполняется самим Mihomo. Чтобы использовать провайдера, укажите его имя в поле use нужной группы.</p>',
    )
  }
  if (isServers()) {
    document.querySelectorAll('#content .item').forEach((row, i) => {
      if (page === 'nodes' && group === 'proxies' && nodeType(items[i]) === 'vless') {
        const actions = row.querySelector('.rowActions')
        actions.insertAdjacentHTML(
          'afterbegin',
          ib('cloneVless:' + i, 'link', 'Собрать ссылку по параметрам узла'),
        )
      }
    })
    syncStudio()
    if (page === 'subscriptions') renderFeedRows()
  }
  notifyDirty()
}
function providerEdit(action, i) {
  const initial = items[i],
    fresh = action === 'new'
  const change = (name, settings) => {
    const doc = codecs.parseDocument(draft)
    if (!doc.get('proxy-providers')) doc.set('proxy-providers', doc.createNode({}))
    if (action === 'delete') doc.deleteIn(['proxy-providers', name])
    else doc.setIn(['proxy-providers', name], doc.createNode(settings))
    const next = doc.toString({ lineWidth: 0 })
    parseItems(next)
    draft = next
    $('result').hidden = true
    showList()
  }
  if (action === 'delete') {
    change(initial.name)
    return
  }
  const value = initial?.value || { type: 'http', url: '', interval: 3600 }
  dialog(
    fresh ? 'Добавить провайдера' : 'Изменить провайдера',
    `<label>Имя провайдера<input id="providerName" required value="${esc(initial?.name)}" ${fresh ? '' : 'readonly'}></label><label>Параметры YAML<textarea spellcheck="false" id="providerSettings" rows="8">${esc(codecs.stringify(value))}</textarea></label><small>Адрес подписки может содержать личный ключ. Используйте только доверенные источники.</small>`,
    'Готово',
    () => {
      const name = $('providerName').value.trim(),
        v = codecs.parse($('providerSettings').value)
      if (!name || (fresh && items.some((r) => r.name === name)))
        throw Error('Выберите уникальное имя провайдера')
      if (!v || !['http', 'file', 'inline'].includes(v.type))
        throw Error('Укажите тип http, file или inline')
      if (v.type === 'http' && !/^https?:\/\//i.test(v.url || '')) throw Error('Укажите URL подписки')
      change(name, v)
    },
  )
}
function changeItem(action, index, value) {
  if (providers()) return providerEdit(action, index)
  const other = action === 'up' ? index - 1 : index + 1
  const move = ['up', 'down'].includes(action)
  let text
  if (core === 'xray') {
    const { modify, applyEdits } = codecs.jsonc
    const change = (s, i, v) =>
      applyEdits(
        s,
        modify(s, [...pathKeys, i], v, { formattingOptions: { tabSize: 2, insertSpaces: true } }),
      )
    text = move
      ? change(change(draft, index, items[other]), other, items[index])
      : change(draft, action === 'new' ? -1 : index, action === 'delete' ? undefined : value)
  } else {
    const doc = codecs.parseDocument(draft)
    const list = doc.getIn(pathKeys)
    if (!Array.isArray(list?.items)) throw Error('Отредактируйте YAML вручную')
    if (move) [list.items[index], list.items[other]] = [list.items[other], list.items[index]]
    else if (action === 'delete') list.items.splice(index, 1)
    else if (action === 'new') list.add(doc.createNode(value))
    else list.items[index] = doc.createNode(value)
    text = doc.toString({ lineWidth: 0 })
  }
  if (!Array.isArray(parseItems(text))) throw Error('Неверный формат')
  draft = text
  $('result').hidden = true
  showList()
}
function editItem(i) {
  if (providers()) return providerEdit(i < 0 ? 'new' : 'edit', i)
  const isNew = i === -1
  const x = core === 'xray'
  let object =
    items[i] ??
    (page === 'rules'
      ? x
        ? { type: 'field', domain: ['domain:example.org'], outboundTag: 'direct' }
        : 'DOMAIN-SUFFIX,example.org,DIRECT'
      : x
        ? { tag: 'direct-2', protocol: 'freedom', settings: {} }
        : group === 'proxies'
          ? { name: 'Example', type: 'socks5', server: 'example.org', port: 1080 }
          : { name: 'Group', type: 'select', proxies: ['DIRECT'] })
  const simple = !x && page === 'rules'
  const value = simple ? object : x ? JSON.stringify(object, null, 2) : codecs.stringify(object)
  dialog(
    isNew ? 'Добавить запись' : 'Редактировать запись',
    `<label>${simple ? 'Правило Mihomo' : x ? 'Объект JSON' : 'Объект YAML'}<textarea spellcheck="false" id="itemValue" required rows="${simple ? 3 : 12}">${esc(value)}</textarea></label><small>Проверьте порядок записей и сохраните изменения в файле.</small>`,
    'Готово',
    () => {
      let t = $('itemValue').value.trim(),
        v = simple ? t : x ? JSON.parse(t) : codecs.parse(t)
      if (!simple && (!v || typeof v !== 'object' || Array.isArray(v))) throw Error('Нужен один объект')
      if (simple && (!t.includes(',') || t.includes('\n')))
        throw Error('Укажите одно правило через запятую')
      changeItem(isNew ? 'new' : 'edit', i, v)
    },
  )
}
function guidedRule(i) {
  const item = items[i],
    x = core === 'xray'
  const options = x
    ? ['domain', 'ip', 'port', 'network', 'protocol', 'inboundTag']
    : [
        'DOMAIN-SUFFIX',
        'DOMAIN',
        'DOMAIN-KEYWORD',
        'IP-CIDR',
        'IP-CIDR6',
        'GEOIP',
        'DST-PORT',
        'NETWORK',
        'MATCH',
      ]
  let field = options[0],
    value = '',
    out = x ? 'direct' : 'DIRECT'
  if (i >= 0) {
    if (x) {
      const keys = Object.keys(item || {}).filter(
        (k) => !['type', 'outboundTag', 'balancerTag'].includes(k),
      )
      if (
        keys.length !== 1 ||
        !options.includes(keys[0]) ||
        item.type !== 'field' ||
        !(item.outboundTag || item.balancerTag)
      )
        return editItem(i)
      field = keys[0]
      value = [item[field]].flat().join('\n')
      out = item.outboundTag || item.balancerTag
    } else {
      const parts = String(item).split(',')
      field = parts[0]
      if (!options.includes(field) || parts.length !== (field === 'MATCH' ? 2 : 3)) return editItem(i)
      value = field === 'MATCH' ? '' : parts[1]
      out = parts.at(-1)
    }
  }
  dialog(
    i < 0 ? 'Добавить правило' : 'Изменить правило',
    `<label>Условие<select id="ruleField">${options.map((k) => '<option ' + (field === k ? 'selected' : '') + '>' + k + '</option>').join('')}</select></label>
 <label id="valueBlock">Значение<textarea id="matchValue" rows="3" spellcheck="false">${esc(value)}</textarea></label>
 <small id="valueHelp"></small>${x ? '<label>Тип направления<select id="ruleKind"><option value="outboundTag">Сервер</option><option value="balancerTag" ' + (item?.balancerTag ? 'selected' : '') + '>Балансировщик</option></select></label>' : ''}<label>${x ? 'Тег направления' : 'Группа или действие'}<input id="ruleOut" required value="${esc(out)}"></label>
 <small>Правила применяются по порядку. Новая запись появится в конце списка.</small>`,
    'Готово',
    () => {
      const k = $('ruleField').value,
        tag = $('ruleOut').value.trim(),
        values = $('matchValue')
          .value.split('\n')
          .map((s) => s.trim())
          .filter(Boolean)
      if (!tag || (!values.length && k !== 'MATCH')) throw Error('Заполните условие и направление')
      if (
        !x &&
        (tag.includes(',') || (k !== 'MATCH' && (values.length !== 1 || values[0].includes(','))))
      )
        throw Error('Укажите одно значение и направление без запятых')
      const rule = x
        ? {
            type: 'field',
            [k]: ['network', 'port'].includes(k) ? values.join(',') : values,
            [$('ruleKind').value]: tag,
          }
        : k === 'MATCH'
          ? 'MATCH,' + tag
          : [k, values[0], tag].join(',')
      changeItem(i < 0 ? 'new' : 'edit', i, rule)
    },
  )
  function hint() {
    const k = $('ruleField').value
    $('valueBlock').hidden = k === 'MATCH'
    $('valueHelp').textContent =
      k === 'MATCH'
        ? 'Все оставшиеся соединения'
        : x
          ? 'По одному значению на строку'
          : 'Введите одно значение'
    $('matchValue').placeholder =
      {
        domain: 'domain:example.org',
        ip: '192.168.1.0/24',
        port: '443',
        network: 'tcp',
        protocol: 'http',
        inboundTag: 'local',
        'IP-CIDR': '192.168.1.0/24',
        'DST-PORT': '443',
        GEOIP: 'private',
        NETWORK: 'tcp',
      }[k] || 'example.org'
  }
  $('ruleField').onchange = hint
  hint()
}
async function checkSave(op) {
  if (busy || readOnly() || !file || (op === 'save' && !isDirty())) return
  busy = true
  notifyDirty()
  const text = draft
  $('result').hidden = false
  $('result').className = 'muted'
  $('result').textContent = 'Идёт проверка…'
  try {
    if ($('links')?.value.trim()) throw Error('Добавьте серверы или очистите поле импорта')
    const pair = pairDirty()
      ? { file: routeDraft.file, text: routeDraft.text, revision: routeDraft.revision }
      : undefined
    const r = await api(op, { ...target(), revision, text, pair })
    if (op === 'save') {
      revision = r.revision
      saved = text
      routeDraft = null
      lastImported = []
      if (isList()) showList()
    }
    const msg =
      op === 'validate'
        ? state.demo || state.trial
          ? 'Синтаксис проверен'
          : 'Ядро приняло конфигурацию'
        : state.trial && !r.unchanged
          ? 'Изменения сохранены в пробной копии'
        : r.unchanged
          ? 'Нет изменений'
          : pair
            ? 'Конфигурация пула и маршрутизация сохранены.'
            : 'Файл сохранён. Предыдущая версия доступна в резервных копиях.'
    $('result').className = 'success'
    $('result').textContent = msg
    toast(msg)
  } catch (e) {
    $('result').className = 'error'
    $('result').textContent = e.message
    toast(e.message.slice(0, 200), true)
  } finally {
    busy = false
    notifyDirty()
    if (page === 'xray') await refreshXrayConnections(renderID)
  }
}
async function showCopies(token) {
  const result = await api('backups')
  if (token !== renderID) return
  copies = result
  $('view').innerHTML =
    head('Резервные копии', btn('makeCopy', 'plus', 'Создать копию', 'primary')) +
    `<section class="card"><p class="hint">Перед сохранением и восстановлением панель создаёт копию файла. Для каждого файла хранятся 15 последних версий.</p><div class="copies">${copies.map((r, i) => `<div class="item backup"><div class="tint ${r.Core}">${icon('file-clock')}</div><div class="clip"><b>${esc(r.File)}</b><div>${date(r.T)} · ${bytes(r.Size)}</div></div><span class="tag">${names[r.Core]}</span><div class="rowActions">${ib('preview:' + i, 'eye', 'Посмотреть')}${ib('copyDownload:' + i, 'download', 'Скачать')}${btn('restore:' + i, 'rotate-ccw', 'Восстановить', 'small')}</div></div>`).join('') || empty('Копий пока нет')}</div></section>`
}
async function configAction(a, arg) {
  const i = Number(arg),
    r = copies[i]
  if (busy) return
  switch (a) {
    case 'core':
      if (canLeave()) {
        editCore = arg
        await render(page)
      }
      break
    case 'validate':
    case 'save':
      await checkSave(a)
      break
    case 'find':
      showFind($('findbar').hidden)
      break
    case 'next':
      findNext()
      break
    case 'undo':
      editor.undo()
      break
    case 'download':
      download(file, draft)
      break
    case 'upload':
      $('upload').click()
      break
    case 'snapshot':
      await api('snapshot', target())
      toast('Копия сохранённого файла создана')
      break
    case 'group':
      group = arg
      showList()
      break
    case 'discard':
      if (canLeave()) {
        routeDraft = null
        lastImported = []
        draft = saved
        showList()
      }
      break
    case 'up':
    case 'down':
      changeItem(a, i)
      break
    case 'new':
      page === 'rules' ? guidedRule(-1) : editItem(-1)
      break
    case 'edit':
      page === 'rules' ? guidedRule(i) : editItem(i)
      break
    case 'delete':
      dialog(
        'Удалить запись?',
        'Изменение останется в черновике до сохранения файла.',
        'Удалить',
        () => changeItem(a, i),
        true,
      )
      break
    case 'makeCopy': {
      const all = Object.entries(files).flatMap(([c, list]) => list.map((f) => ({ core: c, file: f })))
      if (!all.length) throw Error('Нет доступных файлов')
      dialog(
        'Создать резервную копию',
        `<label>Файл<select id="copyFile">${all.map(({ core: c, file: f }, j) => `<option value="${j}">${names[c]} · ${esc(f)}</option>`).join('')}</select></label>`,
        'Создать',
        async () => {
          await api('snapshot', all[$('copyFile').value])
          await render(page)
          toast('Создана копия')
        },
      )
      break
    }
    case 'preview':
    case 'copyDownload': {
      const v = await api('preview', r)
      if (a === 'preview') dialog(r.File, '<pre>' + esc(v.text) + '</pre>')
      else download(r.File, v.text)
      break
    }
    case 'restore': {
      const { revision: rev } = await api('read', r)
      dialog(
        state.trial ? 'Восстановить пробную копию?' : 'Восстановить файл?',
        `Версия <b>${esc(r.File)}</b> от ${date(r.T)} заменит текущее содержимое. Перед записью будет создана копия.`,
        'Восстановить',
        async () => {
          const result = await api('restore', { ...r, revision: rev })
          await render(page)
          toast(result.unchanged ? 'Содержимое уже совпадает' : state.trial ? 'Пробная копия восстановлена' : 'Файл восстановлен')
        },
      )
      break
    }
    default:
      if (a.startsWith('feed')) await feedAction(a, arg)
      else await studioAction(a, arg)
  }
}
