'use strict'
const probeURL = 'https://www.gstatic.com/generate_204'
const xStrategies = [
  ['leastPing', 'Автовыбор по пингу · leastPing'],
  ['roundRobin', 'По очереди · roundRobin'],
  ['random', 'Случайный выбор · random'],
  ['leastLoad', 'Наименьшая нагрузка · leastLoad'],
]
const mStrategies = [
  ['url-test', 'Автовыбор по пингу · url-test'],
  ['round-robin', 'По очереди · round-robin'],
  ['consistent-hashing', 'По адресу назначения'],
  ['sticky-sessions', 'По паре клиент и адрес'],
  ['fallback', 'Резервирование · fallback'],
]
function durationSeconds(value) {
  if (typeof value !== 'string' || !/^(?:\d+[hms])+$/.test(value)) return 0
  return [...value.matchAll(/(\d+)([hms])/g)].reduce(
    (sum, m) => sum + Number(m[1]) * { h: 3600, m: 60, s: 1 }[m[2]],
    0,
  )
}
function yRoute(s) {
  if (typeof s !== 'string') return null
  const parts = s.split(','),
    pos = parts.length - (parts.at(-1) === 'no-resolve' ? 2 : 1)
  if (pos < 1 || ['SUB-RULE', 'AND', 'OR', 'NOT'].includes(parts[0]) || /[(\)]/.test(s)) return null
  return { parts, pos, to: parts[pos] }
}
async function routingDoc(pending = draft) {
  if (!xray()) return { text: pending, file }
  if (parseJSON(pending).routing) return { text: pending, file }
  if (routeDraft) return routeDraft
  const f = files.xray.find((v) => /routing/i.test(v))
  if (!f) throw Error('Не найден файл маршрутизации Xray')
  const v = await api('read', { core: 'xray', file: f })
  return { text: v.text, saved: v.text, file: f, revision: v.revision }
}
function routeDetail(rule) {
  if (typeof rule === 'string') return rule
  return (
    Object.entries(rule)
      .filter(([k]) => !['type', 'outboundTag', 'balancerTag'].includes(k))
      .map(([k, v]) => k + ' · ' + [v].flat().join(', '))
      .join(' / ') +
    ' → ' +
    (rule.outboundTag || rule.balancerTag || '—')
  )
}
async function balancer(plan = null) {
  const pending = plan?.text || draft,
    imported = plan?.names || lastImported
  if (lines().length) throw Error('Сначала нажмите «Добавить в пул» или очистите поле ссылок.')
  const token = renderID,
    x = xray(),
    doc = await routingDoc(pending)
  if (token !== renderID) return
  const config = x ? parseJSON(doc.text) : yamlDoc(doc.text).toJS({ maxAliasCount: 50 })
  const routing = x ? config.routing : config
  if (!routing) throw Error('В выбранном файле нет секции routing')
  const nodes = allNodes(pending),
    tags = nodes.map(nodeName).filter(Boolean)
  const candidates = nodes
    .filter(
      (n) =>
        nodeName(n) &&
        !['freedom', 'blackhole', 'dns', 'direct', 'reject', 'loopback'].includes(nodeType(n)),
    )
    .map(nodeName)
  const rules = routing.rules || [],
    groups = (x ? routing.balancers : config['proxy-groups']) || []
  const strategies = x ? xStrategies : mStrategies
  const oldGroups = groups
    .map((g, i) => [String(i), x ? g.tag : g.name])
    .filter(([i]) => x || ['url-test', 'load-balance', 'fallback'].includes(groups[i].type))
  const allNames = [...tags, ...groups.map((g) => (x ? g.tag : g.name))]
  let proposed = 'pool',
    suffix = 1
  while (allNames.includes(proposed)) proposed = 'pool-' + ++suffix
  dialog(
    'Балансировщик · ' + names[core],
    `<div class="wideForm">
 ${plan ? '<p class="poolTip">Будут добавлены выбранные серверы из подписки · ' + plan.names.length + esc(plan.notice) + '</p>' : ''}<div class="balanceHead"><label>Настройка<select id="poolExisting">${optionsHTML([['-1', 'Новый балансировщик'], ...oldGroups], '-1')}</select></label><label>Имя пула<input id="poolName" required value="${proposed}" maxlength="100"></label></div>
 <div class="splitForm"><section><div class="between"><h3>Серверы</h3><button type="button" class="link" id="toggleAll">Выбрать все</button></div><div class="checkGroup" id="poolTags">${candidates.map((t, i) => `<label class="checkRow"><input type="checkbox" value="${i}"><span>${esc(t)}</span></label>`).join('') || '<small>Добавьте хотя бы один прокси-сервер.</small>'}</div>
 <label>Стратегия<select id="algorithm">${optionsHTML(strategies, '')}</select></label>
 <div id="autoMode" class="autoMode">${icon('activity', 18)}<div><b>Автопереключение</b><small id="autoHint"></small></div></div>
 ${x ? `<label>Если все недоступны<select id="fallback">${optionsHTML([['', 'Выход Xray по умолчанию'], ...tags], '')}</select></label>` : ''}
 <div id="probe"><label>URL проверки<input id="probeURL" type="url" value="${probeURL}"></label>
 <label>Интервал в секундах<input id="probeSec" type="number" min="1" max="86400" value="30"></label>${x ? '<label class="checkRow probeParallel"><input id="probeParallel" type="checkbox" checked>Проверять параллельно</label>' : '<label id="probeDelta">Порог переключения, мс<input id="probeTolerance" type="number" value="0" min="0" max="65535"></label>'}<small>${x ? 'Проверки observatory общие для всех пулов.' : 'Проверки выполняет Mihomo.'}</small></div>
 <div id="probeNote" class="hint"></div></section>
 <section><h3>Направить трафик в пул</h3><p class="hint">Выберите правила, у которых нужно заменить направление. Остальные останутся как есть.</p>
 <div class="checkGroup" id="poolRules">${rules
   .map((r, i) => {
     if (x ? !r || !(r.outboundTag || r.balancerTag) : !yRoute(r)) return ''
     return `<label class="checkRow"><input type="checkbox" value="${i}"><span>${esc(routeDetail(r))}</span></label>`
   })
   .join('')}</div>
 <label id="unrouteBlock" hidden>Куда направить отвязанные правила<select id="unroute"><option value="">Выберите выход</option>${optionsHTML([...new Set(x ? tags : ['DIRECT', 'REJECT', ...tags])], '')}</select></label>
 <label>Дополнительные домены<textarea id="poolDomains" rows="3" placeholder="example.org&#10;example.net"></textarea></label>
 <p class="hint">Каждый домен вместе с поддоменами попадёт в начало списка правил. Оставьте поле пустым, чтобы не добавлять правила.</p>
 <div class="poolTip" id="poolTip"></div>
 <small>${esc(file)}${doc.file !== file ? ' + ' + esc(doc.file) : ''}</small>
 </section></div></div>`,
    'Применить к черновику',
    apply,
  )
  const checks = (id) => [...$(id).querySelectorAll('input')]
  const selected = (id) =>
    checks(id)
      .filter((e) => e.checked)
      .map((e) => Number(e.value))
  const members = () => selected('poolTags').map((i) => candidates[i])
  const old = () => groups[Number($('poolExisting').value)]
  const detached = () =>
    checks('poolRules')
      .filter((el) => el.dataset.linked === 'yes' && !el.checked)
      .map((el) => Number(el.value))
  function update() {
    const watched =
      !x || ['leastPing', 'leastLoad'].includes($('algorithm').value) || !!$('fallback')?.value
    const auto = ['leastPing', 'url-test'].includes($('algorithm').value)
    $('autoMode').hidden = !auto
    if (!x) {
      $('probeDelta').hidden = !auto
      $('probeTolerance').disabled = !auto
    }
    const interval = $('probeSec').value
    $('autoHint').textContent =
      'Ядро проверяет связь через каждый прокси' +
      (interval ? ' каждые ' + interval + ' с' : '') +
      '. Новые соединения идут через самый быстрый доступный сервер.' +
      (members().length < 2 ? ' Для резерва выберите ещё один сервер.' : '')
    $('probe').hidden = !watched
    $('probeURL').disabled = !watched
    $('probeSec').disabled = !watched
    $('unrouteBlock').hidden = !detached().length
    const set = members(),
      extra = x ? tags.filter((t) => !set.includes(t) && set.some((s) => t.startsWith(s))) : []
    const used = selected('poolRules').length || $('poolDomains').value.trim()
    $('poolTip').textContent = extra.length
      ? 'Теги Xray совпадают по префиксу. Добавьте или переименуйте также ' + extra.join(', ')
      : !set.length
        ? 'Выберите серверы'
        : !used
          ? 'Нет привязки к правилам. Пул будет создан без изменения маршрутов.'
          : 'Серверов в пуле · ' + set.length + ' / Выбрано правил · ' + selected('poolRules').length
    $('poolTip').classList.toggle('orange', !!extra.length || !used)
    $('submit').disabled = !set.length || !!extra.length
  }
  function fill() {
    const obj = old(),
      name = obj ? (x ? obj.tag : obj.name) : proposed
    $('poolName').value = name
    $('poolName').readOnly = !!obj
    const strategy = obj
      ? x
        ? obj.strategy?.type || 'random'
        : obj.type === 'load-balance'
          ? obj.strategy || 'consistent-hashing'
          : obj.type
      : strategies[0][0]
    $('algorithm').value = strategy
    if (x) {
      const block = nodes.find((n) => nodeType(n) === 'blackhole')
      $('fallback').value = obj ? obj.fallbackTag || '' : block ? nodeName(block) : ''
      $('probeParallel').checked = config.observatory?.enableConcurrency ?? true
    } else $('probeTolerance').value = obj?.tolerance ?? 0
    for (const el of checks('poolTags')) {
      const tag = candidates[Number(el.value)]
      el.checked = obj
        ? x
          ? obj.selector?.some((s) => tag.startsWith(s))
          : obj.proxies?.includes(tag)
        : imported.length
          ? imported.includes(tag)
          : true
    }
    for (const el of checks('poolRules')) {
      const r = rules[Number(el.value)]
      el.checked = !!obj && (x ? r.balancerTag === name : yRoute(r).to === name)
      el.dataset.linked = el.checked ? 'yes' : 'no'
    }
    const obs = config.observatory
    $('probeURL').value = (x ? obs?.probeUrl || obs?.probeURL : obj?.url) || probeURL
    $('probeSec').value = x ? durationSeconds(obs?.probeInterval) || 30 : obj?.interval || 30
    $('probeNote').textContent = obs
      ? 'В файле уже есть observatory. Его список серверов будет дополнен.'
      : ''
    $('poolDomains').value = ''
    $('unroute').value = ''
    update()
  }
  $('poolExisting').onchange = fill
  $('form').oninput = update
  $('toggleAll').onclick = () => {
    const c = checks('poolTags'),
      all = c.every((e) => e.checked)
    c.forEach((e) => (e.checked = !all))
    $('toggleAll').textContent = all ? 'Выбрать все' : 'Снять выбор'
    update()
  }
  fill()
  function apply() {
    if (token !== renderID || busy) throw Error('Повторно откройте балансировщик')
    const name = $('poolName').value.trim(),
      picked = members(),
      strategy = $('algorithm').value
    const url = $('probeURL').value.trim(),
      seconds = Number($('probeSec').value),
      watch = !$('probe').hidden
    const obj = old(),
      index = Number($('poolExisting').value)
    if (
      !name ||
      name.includes(',') ||
      (!obj && (allNames.includes(name) || (!x && extraNames().includes(name))))
    )
      throw Error('Укажите уникальное имя пула')
    if (!picked.length || !strategy) throw Error('Выберите серверы и стратегию')
    if (
      watch &&
      (!/^https?:\/\/[^/\s]+/i.test(url) || !Number.isInteger(seconds) || seconds < 1 || seconds > 86400)
    )
      throw Error('Проверьте URL и интервал')
    const domains = [
      ...new Set(
        $('poolDomains')
          .value.split(/[\s,]+/)
          .filter(Boolean)
          .map((s) => s.toLowerCase()),
      ),
    ]
    if (domains.some((d) => !/^([\p{L}\d_-]+\.)+[\p{L}\d-]+$/u.test(d)))
      throw Error('Введите домены без протокола и пути')
    const selectedRules = selected('poolRules'),
      unlinked = detached(),
      redirect = $('unroute').value
    if (unlinked.length && !redirect) throw Error('Выберите выход для отвязанных правил')
    let text = doc.text
    if (x) {
      const b = {
        ...obj,
        tag: name,
        selector: picked,
        strategy: obj?.strategy?.type === strategy ? obj.strategy : { type: strategy },
      }
      if (obj?.selector?.some((s) => !candidates.some((t) => t.startsWith(s))))
        throw Error('Пул содержит другие выходы. Отредактируйте его в JSON, чтобы сохранить их.')
      if ($('fallback').value) b.fallbackTag = $('fallback').value
      else delete b.fallbackTag
      text = jsonEdit(text, ['routing', 'balancers', index], b)
      if (watch) {
        if (config.burstObservatory)
          throw Error('Настроен burstObservatory. Управляйте этим пулом через JSON.')
        const obs = config.observatory || {}
        const add = [...new Set([...(obs.subjectSelector || []), ...picked])]
        text = jsonEdit(text, ['observatory'], {
          ...obs,
          subjectSelector: add,
          probeUrl: url,
          probeInterval: seconds + 's',
          enableConcurrency: $('probeParallel').checked,
        })
      }
      for (const i of selectedRules) {
        if (rules[i].balancerTag === name) continue
        const rule = { ...rules[i], balancerTag: name }
        delete rule.outboundTag
        text = jsonEdit(text, ['routing', 'rules', i], rule)
      }
      for (const i of unlinked) {
        const rule = { ...rules[i], outboundTag: redirect }
        delete rule.balancerTag
        text = jsonEdit(text, ['routing', 'rules', i], rule)
      }
      if (domains.length) {
        const rule = { type: 'field', domain: domains.map((d) => 'domain:' + d), balancerTag: name }
        const edits = codecs.jsonc.modify(text, ['routing', 'rules', 0], rule, {
          isArrayInsertion: true,
          formattingOptions: { tabSize: 2, insertSpaces: true },
        })
        text = codecs.jsonc.applyEdits(text, edits)
      }
      const updated = parseJSON(text)
      if (!updated.routing.balancers?.some((g) => g.tag === name)) throw Error('Не удалось добавить пул')
    } else {
      const yaml = yamlDoc(text)
      if (obj?.proxies?.some((tag) => !candidates.includes(tag)))
        throw Error('В группу вложены другие группы или служебные выходы. Используйте редактор групп.')
      const grp = {
        ...obj,
        name,
        proxies: picked,
        url,
        interval: seconds,
        type: ['fallback', 'url-test'].includes(strategy) ? strategy : 'load-balance',
      }
      if (grp.type === 'load-balance') grp.strategy = strategy
      else {
        delete grp.strategy
        delete grp['hash-key']
      }
      if (grp.type !== 'url-test') delete grp.tolerance
      else {
        const tolerance = Number($('probeTolerance').value)
        if (!Number.isInteger(tolerance) || tolerance < 0 || tolerance > 65535)
          throw Error('Проверьте порог переключения')
        grp.tolerance = tolerance
        grp.lazy = false
      }
      if (!yaml.get('proxy-groups')) yaml.set('proxy-groups', yaml.createNode([]))
      if (index === -1) yaml.get('proxy-groups').add(yaml.createNode(grp))
      else yaml.setIn(['proxy-groups', index], yaml.createNode(grp))
      for (const i of [...selectedRules, ...unlinked]) {
        const r = yRoute(rules[i])
        r.parts[r.pos] = unlinked.includes(i) ? redirect : name
        yaml.setIn(['rules', i], r.parts.join(','))
      }
      if (domains.length) {
        if (!yaml.get('rules')) yaml.set('rules', yaml.createNode([]))
        yaml
          .get('rules')
          .items.unshift(...domains.map((d) => yaml.createNode('DOMAIN-SUFFIX,' + d + ',' + name)))
      }
      text = yaml.toString({ lineWidth: 0 })
      yamlDoc(text)
    }
    if (file === doc.file) draft = text
    else {
      routeDraft = { ...doc, text }
      draft = pending
    }
    lastImported = []
    group = x ? 'proxies' : 'proxy-groups'
    $('result').hidden = true
    showList()
    if (page === 'subscriptions') feedSelection.clear()
    if (page === 'subscriptions') renderFeedRows()
    toast('Пул «' + name + '» добавлен в черновик. Проверьте и сохраните изменения.')
  }
}
