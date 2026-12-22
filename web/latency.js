'use strict'
// A TCP handshake from the panel is a point-in-time measurement.
// Routing decisions are made by the core's independent end-to-end checks.
let pingState = null
const pingKey = (n) => n.address.toLowerCase() + '\n' + n.port
const demoPings = [44, 27, 69, -1, 50, 37]
function resetPings(data, parsed) {
  const sample = data.id === 'sample'
  pingState = {
    sample,
    token: data.ticket,
    results: new Map(),
    waiting: new Set(),
    sort: false,
    job: null,
    time: null,
  }
  if (sample) parsed.nodes.forEach((n, i) => pingState.results.set(pingKey(n), demoPings[i]))
}
function pingReady() {
  return !!(pingState?.sample || pingState?.token)
}
function pingView(n, i, fast) {
  const key = pingKey(n),
    ms = pingState.results.get(key),
    pending = pingState.waiting.has(key)
  const text = pending
    ? '…'
    : ms === -1
      ? 'Нет ответа'
      : ms === -2
        ? 'Недоступно'
        : ms > 0
          ? ms + ' мс'
          : 'Проверить'
  const title =
    ms === -2
      ? 'Нет публичного адреса или этот формат недоступен для проверки'
      : 'Измерить TCP-пинг до сервера'
  return btn(
    'feedPing:' + i,
    '',
    text,
    'pingResult ' +
      (pending
        ? 'muted'
        : ms === fast && ms > 0
          ? 'pingBest'
          : ms < 0
            ? 'orange'
            : ms > 0
              ? ''
              : 'blue'),
    `title="${title}" ${!pingReady() || pingState.job ? 'disabled' : ''}`,
  )
}
function pingSummary() {
  const el = $('pingInfo'),
    b = $('pingRun'),
    st = pingState
  if (!el || !st) return
  const found = feedFiltered(),
    used = feedSelection.size,
    job = st.job
  const fastest = found
    .map(({ n }) => ({ n, ms: st.results.get(pingKey(n)) }))
    .filter((x) => x.ms > 0)
    .sort((a, b) => a.ms - b.ms)[0]
  const unavailable = found.filter(({ n }) => st.results.get(pingKey(n)) === -1).length
  const prefix = st.sample ? 'Демо-замеры' : state.demo ? 'С компьютера' : 'С роутера'
  b.disabled = !job && (!pingReady() || (!found.length && !used))
  b.innerHTML =
    icon(job ? 'square' : 'activity', 16) +
    (job ? 'Остановить' : used ? 'Пинг выбранных' : 'Проверить пинг')
  $('pingSort').innerHTML = 'TCP-пинг ' + icon(st.sort ? 'arrow-down' : 'arrow-left-right', 13)
  $('pingSort').setAttribute('aria-pressed', String(st.sort))
  if (!pingReady())
    el.textContent = 'Пинг доступен для подписки по ссылке или сохранённого списка на роутере.'
  else if (job) el.textContent = prefix + ' · Проверено ' + job.done + ' из ' + job.total
  else if (fastest)
    el.innerHTML = `<span>${prefix}${st.time ? ' · ' + st.time : ''}</span><b>${esc(fastest.n.tag.replace(/^[\u{1F1E6}-\u{1F1FF}]{2}\s*/u, ''))} · ${fastest.ms} мс</b>${unavailable ? '<span>Без ответа · ' + unavailable + '</span>' : ''}`
  else
    el.textContent =
      prefix +
      ' · ' +
      (unavailable ? 'Без ответа · ' + unavailable : 'Время подключения к порту сервера')
  return fastest?.ms
}
async function runFeedPing(arg) {
  const st = pingState,
    token = renderID
  if (!st || !pingReady()) return
  if (st.job) {
    st.job.stop = true
    $('pingRun').disabled = true
    $('pingInfo').textContent = 'Завершаю текущие замеры…'
    return
  }
  const rows =
    arg !== undefined && arg !== ''
      ? [feedParsed.nodes[+arg]]
      : feedSelection.size
        ? feedParsed.nodes.filter((n) => feedSelection.has(feedKey(n)))
        : feedFiltered().map(({ n }) => n)
  const distinct = [...new Map(rows.map((n) => [pingKey(n), n])).values()]
  if (distinct.length > 100) throw Error('Для проверки отметьте до 100 серверов или уточните поиск')
  if (!distinct.length) return
  const job = (st.job = { stop: false, total: distinct.length, done: 0 })
  const active = () => st === pingState && token === renderID && !!$('feedRows')
  st.waiting = new Set(distinct.map(pingKey))

  renderFeedRows()
  try {
    for (let i = 0; i < distinct.length; i += 4) {
      if (job.stop || !active()) break
      const slice = distinct.slice(i, i + 4)
      let delays
      if (st.sample) {
        await new Promise((resolve) => setTimeout(resolve, 300))
        delays = slice.map((n) => demoPings[feedParsed.nodes.indexOf(n)])
      } else {
        const reply = await api('feedPing', {
          ticket: st.token,
          endpoints: slice.map((n) => ({ host: n.address, port: n.port })),
        })
        delays = reply.delays
      }
      if (!active() || job.stop) break
      slice.forEach((n, k) => {
        const key = pingKey(n)
        st.results.set(key, delays[k])
        st.waiting.delete(key)
      })
      job.done += slice.length
      st.time = new Date().toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit' })
      renderFeedRows()
    }
  } finally {
    st.job = null
    st.waiting.clear()
    if (active()) renderFeedRows()
  }
}
