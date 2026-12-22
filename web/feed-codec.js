'use strict'
// Parse only selected server fields. Never import routes, listeners, DNS,
// certificate paths, provider URLs or scripts from an external profile.
const Feeds = (() => {
  const check = (v, m = 'Некорректная запись') => {
    if (!v) throw Error(m)
  }
  const decode64 = (s) => {
    const plain = atob(s.replace(/\s+/g, '').replace(/-/g, '+').replace(/_/g, '/'))
    return new TextDecoder('utf-8', { fatal: true }).decode(
      Uint8Array.from(plain, (c) => c.charCodeAt(0)),
    )
  }
  const tagName = (s) =>
    String(s || '')
      .replace(/[\u0000-\u001f\u007f,]/g, ' ')
      .replace(/\s+/g, ' ')
      .trim()
      .slice(0, 120)
  const hostString = (h) => (h.includes(':') && !h.startsWith('[') ? '[' + h + ']' : h)
  const safeHost = (s) => typeof s === 'string' && s.length && s.length < 256 && !/[\s\\/#?@]/.test(s)
  const placeholder = '00000000-0000-4000-8000-000000000001'
  function standard(line, core) {
    const n = VLESS.parse(line, core)
    check(
      !n.extra || !Object.hasOwn(n.extra, 'downloadSettings'),
      'Сложный профиль XHTTP требует ручной проверки',
    )
    return { ...n, kind: 'vless' }
  }
  function ss(host, port, tag, method, password) {
    check(safeHost(host) && Number.isInteger(+port) && port > 0 && port <= 65535)
    check(typeof password === 'string' && password.length && typeof method === 'string')
    check(
      /^(?:aes-(128|256)-gcm|chacha20-ietf-poly1305|2022-blake3-(?:aes-(128|256)-gcm|chacha20-poly1305))$/i.test(
        method,
      ),
      'Метод Shadowsocks не поддерживается',
    )
    return {
      kind: 'ss',
      tag: tag || host,
      address: host,
      port: +port,
      net: 'tcp',
      sec: method,
      password,
      method,
      warnings: [],
    }
  }
  function ssURI(input) {
    const [addr, name] = input.slice(5).split('#')
    const [main, q] = addr.split('?')
    check(!new URLSearchParams(q).get('plugin'), 'Shadowsocks с плагином требует ручной настройки')
    const source = main.includes('@') ? main : decode64(main)
    const pos = source.lastIndexOf('@')
    check(pos > 0)
    const raw = decodeURIComponent(source.slice(0, pos)),
      account = raw.includes(':') ? raw : decode64(raw)
    const split = account.indexOf(':'),
      server = new URL('ss://' + source.slice(pos + 1))
    check(split > 0)
    return ss(
      server.hostname.replace(/^\[|\]$/g, ''),
      server.port,
      decodeURIComponent(name || ''),
      account.slice(0, split),
      account.slice(split + 1),
    )
  }
  function other(proto, spec, secret, core, cipher) {
    check(safeHost(spec.address) && typeof secret === 'string' && secret)
    const n = standard(VLESS.uri({ ...spec, uuid: proto === 'trojan' ? placeholder : secret }), core)
    n.kind = proto
    if (proto === 'trojan') n.password = secret
    else {
      check(
        !cipher || ['auto', 'aes-128-gcm', 'chacha20-poly1305', 'none', 'zero'].includes(cipher),
        'Неизвестный шифр VMess',
      )
      n.cipher = cipher || 'auto'
      if (n.sec === 'none' && !['none', 'zero'].includes(n.cipher))
        n.warnings = ['Без TLS. Шифрование VMess · ' + n.cipher]
    }
    return n
  }
  function fromLink(raw, core) {
    const line = raw.trim().replace(/(^|[|=]\s*)(vless|vmess|trojan|ss)\\:\/\//i, '$1$2://')
    if (/^(?:.*?[|=]\s*)?vless\\?:/i.test(line)) return standard(line, core)
    const named = line.match(/^(.+?)\s*[|=]\s*((?:trojan|ss|vmess):\/\/.*)$/i)
    if (named) return { ...fromLink(named[2], core), tag: named[1].trim() }
    if (/^ss:\/\//i.test(line)) return ssURI(line)
    if (/^trojan:\/\//i.test(line)) {
      const u = new URL(line),
        params = Object.fromEntries(u.searchParams)
      check(!u.password && !params.plugin)
      params.security = params.security || 'tls'
      return other(
        'trojan',
        {
          address: decodeURIComponent(u.hostname),
          port: u.port,
          tag: decodeURIComponent(u.hash.slice(1)),
          params,
        },
        decodeURIComponent(u.username),
        core,
      )
    }
    if (/^vmess:\/\//i.test(line)) {
      const rawJSON = decode64(line.slice(8).split('#')[0])
      return vmess(JSON.parse(rawJSON), core)
    }
    throw Error('Протокол пока не поддерживается')
  }
  function vmess(obj, core) {
    check(obj && typeof obj === 'object')
    check(!Number(obj.alterId), 'Legacy VMess с alterId требует ручной настройки')
    check(!Number(obj.aid), 'Legacy VMess с alterId требует ручной настройки')
    check(
      !obj.type || obj.type === 'none' || obj.net === 'grpc',
      'Тип заголовка VMess не поддерживается',
    )
    const params = {
      type: String(obj.net || 'tcp').toLowerCase(),
      security: obj.tls === true ? 'tls' : obj.tls || 'none',
      fp: obj.fp,
      sni: obj.sni,
      alpn: obj.alpn,
      host: obj.host,
    }
    if (obj.net === 'grpc') params.serviceName = obj.path
    else params.path = obj.path
    return other(
      'vmess',
      { address: obj.add, port: obj.port, tag: obj.ps, params },
      obj.id,
      core,
      obj.scy,
    )
  }
  function fromObject(obj, core, title) {
    if (typeof obj === 'string') return fromLink(obj, core)
    check(obj && typeof obj === 'object')
    if (obj.add && obj.id && obj.port) return vmess(obj, core)
    const x = !!obj.protocol,
      kind = x ? obj.protocol : obj.type
    const tag = title || obj.tag || obj.name
    if (['ss', 'shadowsocks'].includes(kind)) {
      const v = x ? obj.settings?.servers?.[0] || obj.settings : obj
      check(v && !v.plugin)
      return ss(x ? v.address : v.server, v.port, tag, x ? v.method : v.cipher, v.password)
    }
    check(['vless', 'vmess', 'trojan'].includes(kind), 'Протокол пока не поддерживается')
    check(
      !obj['skip-cert-verify'] && !obj.streamSettings?.tlsSettings?.allowInsecure,
      'Сертификат не проверяется',
    )
    const n = VLESS.fromProxy(obj, x ? 'xray' : 'mihomo')
    if (!x && obj['xhttp-opts']?.['download-settings']) throw Error('Сложный профиль XHTTP')
    n.tag = tag
    if (kind === 'trojan') {
      const v = x ? obj.settings?.servers?.[0] || obj.settings : obj
      if (x) {
        n.address = v.address
        n.port = v.port
      } else if (!obj['reality-opts']) n.params.security = 'tls'
      return other('trojan', n, v.password, core)
    }
    if (kind === 'vmess') {
      const user = obj.settings?.vnext?.[0]?.users?.[0] || obj.settings || obj
      check(!Number(user.alterId), 'Legacy VMess с alterId требует ручной настройки')
      return other('vmess', n, n.uuid, core, x ? user.security : obj.cipher)
    }
    check(safeHost(n.address))
    return standard(VLESS.uri(n), core)
  }
  function convert(n, core) {
    const x = core === 'xray'
    if (n.kind === 'ss') {
      return x
        ? {
            tag: n.tag,
            protocol: 'shadowsocks',
            settings: {
              servers: [{ address: n.address, port: n.port, method: n.method, password: n.password }],
            },
          }
        : {
            name: n.tag,
            type: 'ss',
            server: n.address,
            port: n.port,
            cipher: n.method,
            password: n.password,
            udp: true,
          }
    }
    const proxy = VLESS.convert(n, core)
    if (n.kind === 'vless') return proxy
    if (x) {
      proxy.protocol = n.kind
      if (n.kind === 'trojan')
        proxy.settings = { servers: [{ address: n.address, port: n.port, password: n.password }] }
      else proxy.settings.vnext[0].users = [{ id: n.uuid, alterId: 0, security: n.cipher }]
    } else {
      proxy.type = n.kind
      delete proxy['packet-encoding']
      delete proxy.encryption
      delete proxy.flow
      if (n.kind === 'trojan') {
        delete proxy.uuid
        delete proxy.tls
        if (proxy.servername) {
          proxy.sni = proxy.servername
          delete proxy.servername
        }
        proxy.password = n.password
      } else {
        proxy.alterId = 0
        proxy.cipher = n.cipher
      }
    }
    return proxy
  }
  function parse(source, core) {
    let s = source.replace(/^\uFEFF/, '').trim()
    check(s.length && s.length <= 1572864, 'Размер подписки должен быть от 1 байта до 1,5 МиБ')
    let format = 'Ссылки'
    if (/^[a-z0-9_+\-/=\s]+$/i.test(s)) {
      try {
        s = decode64(s).trim()
        format = 'Base64'
      } catch {
        throw Error('Не удалось декодировать Base64')
      }
    }
    check(!s.startsWith('<'), 'Вместо подписки получена веб-страница')
    const entries = []
    const push = (v, t) => {
      check(entries.length < 1500, 'В подписке больше 1500 записей')
      entries.push([v, t])
    }
    if (
      /^[\[{]/.test(s) ||
      /(?:^|\n)\s*(?:proxies|outbounds|server|type|protocol|name):/m.test(s) ||
      /^---/.test(s)
    ) {
      let root
      try {
        if (/^[\[{]/.test(s)) {
          try {
            root = JSON.parse(s)
          } catch {
            const errors = []
            root = codecs.jsonc.parse(s, errors, { allowTrailingComma: true })
            if (errors.length) throw Error('JSON')
          }
          format = 'JSON'
        } else {
          root = codecs.parse(s, { maxAliasCount: 30 })
          format = 'YAML'
        }
      } catch {
        throw Error('Не удалось прочитать JSON или YAML подписки')
      }
      for (const obj of Array.isArray(root) ? root : [root]) {
        if (Array.isArray(obj?.outbounds)) {
          const nodes = obj.outbounds.filter(
            (o) => !['direct', 'freedom', 'blackhole', 'dns', 'block', 'loopback'].includes(o?.protocol),
          )
          for (const v of nodes) push(v, nodes.length === 1 ? obj.remarks || obj.ps : '')
        } else if (Array.isArray(obj?.proxies)) for (const v of obj.proxies) push(v)
        else push(obj)
      }
    } else
      for (const line of s.split(/\r?\n/)) {
        if (line.trim() && !/^\s*(#|;|\/\/)/.test(line)) push(line)
      }
    const nodes = [],
      errors = [],
      seen = new Set(),
      tags = new Set()
    let duplicate = 0
    for (const [v, title] of entries) {
      try {
        const n = fromObject(v, core, title)
        const raw = tagName(n.tag) || tagName(n.address)
        n.tag = raw
        const key = JSON.stringify(convert(n, core))
        if (seen.has(key)) {
          duplicate++
          continue
        }
        seen.add(key)
        let i = 2
        while (tags.has(n.tag)) n.tag = i++ + ' · ' + raw
        tags.add(n.tag)
        nodes.push(n)
      } catch (e) {
        // No raw parser exception or subscription URL should appear in UI errors.
        const msg = String(e.message)
        const safe = msg.includes('PQV')
          ? 'Проверка PQV требует Xray'
          : msg.includes('Протокол пока')
            ? 'Другой протокол'
            : msg.includes('XHTTP')
              ? 'Неподдерживаемые параметры XHTTP'
              : 'Некорректный или неподдерживаемый формат'
        errors.push(safe)
      }
    }
    if (!nodes.length)
      throw Error(
        'Нет совместимых серверов для ' +
          (core === 'xray' ? 'Xray' : 'Mihomo') +
          '. ' +
          (errors[0] || 'Проверьте подписку.'),
      )
    return { nodes, errors, format, duplicate }
  }
  return { parse, convert, fromLink }
})()
if (typeof module !== 'undefined') module.exports = Feeds
