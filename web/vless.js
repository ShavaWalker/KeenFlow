'use strict'
// A pure, local codec. It never fetches a URI or writes it to storage.
const VLESS = (() => {
  const clean = (o) =>
    Object.fromEntries(Object.entries(o).filter(([, v]) => v !== undefined && v !== ''))
  const assert = (ok, message) => {
    if (!ok) throw Error(message)
  }
  const known =
    'type security encryption flow sni fp pbk sid spx pqv support-x25519mlkem768 x_padding_bytes path host serviceName mode alpn authority headerType extra packetEncoding'.split(
      ' ',
    )
  function decode(s) {
    try {
      return decodeURIComponent(s)
    } catch {
      throw Error('Неверное кодирование символов в ссылке')
    }
  }
  function parse(line, core = 'xray') {
    assert(line.length <= 32768, 'Слишком длинная ссылка')
    const parts = line
      .trim()
      .replace(/vless\\:\/\//i, 'vless://')
      .match(/^(?:(.+?)\s*[|=]\s*)?(vless:.*)$/i)
    assert(parts, 'Ожидается vless://… или тег | vless://…')
    const input = parts[2].replace(/^vless:\/{0,2}/i, 'vless://')
    assert(!/[\r\n\t]/.test(input) && !/%(?![0-9a-f]{2})/i.test(input), 'Некорректная ссылка')
    let u
    try {
      u = new URL(input)
    } catch {
      throw Error('Проверьте адрес, UUID и порт')
    }
    assert(!u.password && (!u.pathname || u.pathname === '/'), 'Неожиданный путь или пароль в адресе')
    const uuid = decode(u.username)
    assert(/^[a-f\d]{8}-(?:[a-f\d]{4}-){3}[a-f\d]{12}$/i.test(uuid), 'Нужен корректный UUID')
    const address = decode(u.hostname).replace(/^\[|\]$/g, '')
    assert(address && !/[\s\\/#?@]/.test(address), 'Проверьте адрес сервера')
    const port = Number(u.port)
    assert(port >= 1 && port <= 65535, 'Порт должен быть от 1 до 65535')
    const tag = String(parts[1] || decode(u.hash.slice(1)) || address).trim()
    assert(tag && !/[\x00-\x1f]/.test(tag), 'Некорректный тег')
    const p = Object.create(null),
      warnings = []
    for (const [k, v] of u.searchParams) {
      assert(!Object.hasOwn(p, k), 'Параметр указан дважды')
      p[k] = ['sni', 'host'].includes(k) ? v.replace(/\\\./g, '.') : v
      if (v && !known.includes(k)) warnings.push('Не перенесён параметр ' + k.slice(0, 40))
    }
    assert(
      !p.allowInsecure || /^(0|false)$/i.test(p.allowInsecure),
      'Ссылка с отключённой проверкой сертификата не поддерживается',
    )
    let net = (p.type || 'tcp').toLowerCase()
    if (net === 'raw') net = 'tcp'
    if (net === 'splithttp') net = 'xhttp'
    const sec = (p.security || 'none').toLowerCase()
    assert(
      ['tcp', 'xhttp', 'ws', 'grpc', 'httpupgrade'].includes(net),
      'Поддерживаются TCP, XHTTP, WS, gRPC и HTTPUpgrade',
    )
    assert(['reality', 'tls', 'none'].includes(sec), 'Неизвестный тип защиты')
    assert(!p.headerType || p.headerType === 'none', 'Заголовок TCP требует ручной настройки')
    if (sec === 'reality') {
      if (p.pqv) {
        assert(/^[a-zA-Z0-9_-]{2603}$/.test(p.pqv), 'Неверный формат ключа ML-DSA-65')
        assert(core === 'xray', 'Для проверки PQV требуется Xray. Mihomo 1.19.35 её не поддерживает')
      }
      assert(p.sni, 'Укажите SNI для Reality')
      assert(/^[\w-]{43}$/.test(p.pbk || ''), 'Проверьте публичный ключ Reality (43 символа)')
      assert(
        /^(?:[a-f\d]{2}){0,8}$/i.test(p.sid || ''),
        'SID должен содержать до 8 пар шестнадцатеричных цифр',
      )
      if (!p.fp) p.fp = 'chrome'
      if (core === 'mihomo' && p.spx) warnings.push('Mihomo не использует SPX')
    } else if (p.pbk || p.sid || p.spx || p.pqv)
      throw Error('Для параметров Reality выберите security=reality')
    if (sec === 'none' && (!p.encryption || p.encryption === 'none'))
      warnings.push('Нет шифрования канала. Используйте только в доверенной сети')
    if (p.flow)
      assert(
        net === 'tcp' && /^xtls-rprx-vision(-udp443)?$/.test(p.flow),
        'Для Vision нужен транспорт TCP',
      )
    if (net === 'xhttp' && p.mode)
      assert(['auto', 'packet-up', 'stream-up', 'stream-one'].includes(p.mode), 'Проверьте режим XHTTP')
    if (net === 'grpc' && p.mode) assert(['gun', 'multi'].includes(p.mode), 'Проверьте режим gRPC')
    let extra
    if (p.extra) {
      assert(net === 'xhttp', 'Параметр extra доступен для XHTTP')
      try {
        extra = JSON.parse(p.extra)
      } catch {
        throw Error('Параметр extra должен содержать JSON')
      }
      assert(extra && typeof extra === 'object' && !Array.isArray(extra), 'Ожидается объект extra')
      if (core === 'mihomo')
        assert(
          Object.keys(extra).every((k) => ['mode', 'xPaddingBytes', 'host', 'path'].includes(k)),
          'Расширенные параметры XHTTP требуют Xray',
        )
      if (!p.mode && extra.mode) p.mode = extra.mode
      if (!p.path && extra.path) p.path = extra.path
      if (!p.host && extra.host) p.host = extra.host
    }
    if (net === 'xhttp' && (p.x_padding_bytes || extra?.xPaddingBytes)) {
      const padding = extra?.xPaddingBytes || p.x_padding_bytes
      assert(
        typeof padding === 'string' && /^\d+(-\d+)?$/.test(padding),
        'Проверьте размер дополнения XHTTP',
      )
      extra = { ...extra, xPaddingBytes: padding }
      p.x_padding_bytes = padding
    }
    if (p.packetEncoding && core === 'xray')
      warnings.push('packetEncoding задаётся отдельно в настройках Xray')
    if (core === 'mihomo' && net === 'grpc' && (p.authority || p.mode === 'multi'))
      warnings.push('Mihomo не переносит authority и multi для gRPC')
    const params = { ...p, type: net, security: sec, encryption: p.encryption || 'none' }
    return { tag, address, port, uuid, net, sec, params, extra, warnings }
  }
  function uri(n) {
    const host =
      n.address.includes(':') && !n.address.startsWith('[') ? '[' + n.address + ']' : n.address
    const p = new URLSearchParams(clean(n.params))
    return `vless://${encodeURIComponent(n.uuid)}@${host}:${n.port}?${p.toString().replace(/\+/g, '%20')}${n.tag ? '#' + encodeURIComponent(n.tag) : ''}`
  }
  function convert(n, core) {
    const { tag, address, port, uuid, net, sec, params: p, extra } = n
    const alpn = p.alpn
      ? p.alpn
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean)
      : undefined
    if (core === 'xray') {
      const user = clean({ id: uuid, encryption: p.encryption, flow: p.flow })
      const stream = { network: net, security: sec }
      if (sec === 'reality')
        stream.realitySettings = clean({
          serverName: p.sni,
          fingerprint: p.fp,
          publicKey: p.pbk,
          shortId: p.sid,
          spiderX: p.spx,
          mldsa65Verify: p.pqv,
        })
      if (sec === 'tls') stream.tlsSettings = clean({ serverName: p.sni, fingerprint: p.fp, alpn })
      if (net === 'xhttp')
        stream.xhttpSettings = clean({
          path: p.path || '/',
          host: p.host,
          mode: p.mode || 'auto',
          extra,
        })
      if (net === 'grpc')
        stream.grpcSettings = clean({
          serviceName: p.serviceName,
          authority: p.authority,
          multiMode: p.mode === 'multi',
        })
      if (net === 'ws' || net === 'httpupgrade')
        stream[net + 'Settings'] = clean({ path: p.path || '/', host: p.host })
      return {
        tag,
        protocol: 'vless',
        settings: { vnext: [{ address, port, users: [user] }] },
        streamSettings: stream,
      }
    }
    const proxy = clean({
      name: tag,
      type: 'vless',
      server: address,
      port,
      uuid,
      udp: true,
      network: net === 'httpupgrade' ? 'ws' : net,
      tls: sec !== 'none',
      servername: sec !== 'none' ? p.sni : undefined,
      'client-fingerprint': sec !== 'none' ? p.fp : undefined,
      flow: p.flow,
      alpn: sec === 'tls' ? alpn : undefined,
      encryption: p.encryption === 'none' ? undefined : p.encryption,
      'packet-encoding': p.packetEncoding || 'xudp',
    })
    if (sec === 'reality')
      proxy['reality-opts'] = clean({
        'public-key': p.pbk,
        'short-id': p.sid,
        'support-x25519mlkem768': p['support-x25519mlkem768']
          ? ['true', '1'].includes(p['support-x25519mlkem768'])
          : undefined,
      })
    if (net === 'ws' || net === 'httpupgrade')
      proxy['ws-opts'] = clean({
        path: p.path || '/',
        headers: p.host ? { Host: p.host } : undefined,
        'v2ray-http-upgrade': net === 'httpupgrade' ? true : undefined,
      })
    if (net === 'grpc') proxy['grpc-opts'] = { 'grpc-service-name': p.serviceName || '' }
    if (net === 'xhttp')
      proxy['xhttp-opts'] = clean({
        path: p.path || '/',
        host: p.host,
        mode: p.mode || 'auto',
        'x-padding-bytes': extra?.xPaddingBytes,
      })
    return proxy
  }
  function fromProxy(v, core) {
    const x = core === 'xray',
      s = v.streamSettings || {},
      remote = v.settings?.vnext?.[0] || v.settings || {},
      user = remote.users?.[0] || remote
    const r = x ? s.realitySettings || s.tlsSettings || {} : v['reality-opts'] || {}
    const sec = x ? s.security || 'none' : v['reality-opts'] ? 'reality' : v.tls ? 'tls' : 'none'
    const net = x
      ? s.network || 'tcp'
      : v['ws-opts']?.['v2ray-http-upgrade']
        ? 'httpupgrade'
        : v.network || 'tcp'
    const opts = x ? s[net + 'Settings'] || {} : v[(net === 'httpupgrade' ? 'ws' : net) + '-opts'] || {}
    return {
      tag: x ? v.tag : v.name,
      address: x ? remote.address : v.server,
      port: x ? remote.port : v.port,
      uuid: x ? user.id : v.uuid,
      params: clean({
        type: net,
        security: sec,
        encryption: (x ? user.encryption : v.encryption) || 'none',
        flow: x ? user.flow : v.flow,
        sni: x ? r.serverName : v.servername || v.sni,
        fp: x ? r.fingerprint : v['client-fingerprint'],
        pbk: x ? r.publicKey || r.password : r['public-key'],
        sid: x ? r.shortId : r['short-id'],
        spx: r.spiderX,
        pqv: r.mldsa65Verify || r['mldsa65-verify'],
        'support-x25519mlkem768': r['support-x25519mlkem768'],
        x_padding_bytes: opts.xPaddingBytes || opts['x-padding-bytes'],
        alpn: (x ? r.alpn : v.alpn)?.join(','),
        path: opts.path,
        host: opts.host || opts.headers?.Host,
        serviceName: opts.serviceName || opts['grpc-service-name'],
        authority: opts.authority,
        mode: opts.mode || (opts.multiMode ? 'multi' : undefined),
        extra: opts.extra ? JSON.stringify(opts.extra) : undefined,
        packetEncoding: x ? undefined : v['packet-encoding'],
      }),
    }
  }
  return { parse, convert, uri, fromProxy }
})()
if (typeof module !== 'undefined') module.exports = VLESS
