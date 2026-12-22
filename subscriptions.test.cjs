const test = require('node:test')
const assert = require('node:assert/strict')
global.window = {}
require('./web/vendor/codecs.js')
global.codecs = window.codecs
global.VLESS = require('./web/vless.js')
const Feeds = require('./web/feed-codec.js')
const b64 = (s) => Buffer.from(s).toString('base64url')
const id = '00000000-0000-4000-8000-000000000001'
const vless =
  'vless://' +
  id +
  '@one.example.org:443?security=reality&pbk=' +
  'a'.repeat(43) +
  '&sni=host.example.org&sid=1234&fp=firefox'
const pqv = vless + '&type=tcp&pqv=' + 'A'.repeat(2603) + '#TCP'
const xhttp =
  vless.replace('vless:', 'vless\\:').replace('host.', 'host\\.') +
  '&type=xhttp&path=%2Fa%2Fb%2F&extra=' +
  encodeURIComponent(JSON.stringify({ mode: 'auto', xPaddingBytes: '100-1000' })) +
  '&x_padding_bytes=100-1000&support-x25519mlkem768=true#XHTTP'
test('Base64 mixed Reality transports and PQV', () => {
  const text = b64([pqv, xhttp, xhttp, 'unsupported://example.org'].join('\r\n'))
  const x = Feeds.parse(text, 'xray')
  assert.equal(x.format, 'Base64')
  assert.equal(x.nodes.length, 2)
  assert.equal(x.duplicate, 1)
  assert.equal(x.errors.length, 1)
  const [a, b] = x.nodes.map((n) => Feeds.convert(n, 'xray').streamSettings)
  assert.equal(a.realitySettings.mldsa65Verify, 'A'.repeat(2603))
  assert.equal(b.realitySettings.serverName, 'host.example.org')
  assert.equal(b.xhttpSettings.extra.xPaddingBytes, '100-1000')
  assert.equal(b.xhttpSettings.path, '/a/b/')
  const m = Feeds.parse(text, 'mihomo')
  assert.equal(m.nodes.length, 1)
  assert.match(m.errors[0], /PQV/)
  const proxy = Feeds.convert(m.nodes[0], 'mihomo')
  assert.equal(proxy['xhttp-opts']['x-padding-bytes'], '100-1000')
  assert.equal(proxy['reality-opts']['support-x25519mlkem768'], true)
})
test('Import raw, named and mixed links into both cores', () => {
  const vmess =
    'vmess://' +
    b64(
      JSON.stringify({
        add: 'vm.example.org',
        port: '443',
        id,
        aid: '0',
        ps: 'V',
        net: 'ws',
        tls: 'tls',
        path: '/path',
      }),
    )
  const trojan = 'name | trojan://test%3Aa@two.example.org:443?security=tls&sni=two.example.org'
  const ss = 'name = ss://' + b64('aes-256-gcm:test') + '@ss.example.org:443#s'
  for (const core of ['xray', 'mihomo']) {
    const rows = Feeds.parse([vless, vmess, trojan, ss].join('\n'), core).nodes
    assert.deepEqual(
      rows.map((n) => n.kind),
      ['vless', 'vmess', 'trojan', 'ss'],
    )
    assert.equal(new Set(rows.map((n) => n.tag)).size, 4)
    assert.equal(rows[2].password, 'test:a')
    const out = rows.map((n) => Feeds.convert(n, core))
    assert.deepEqual(
      out.map((n) => n.protocol || n.type),
      ['vless', 'vmess', 'trojan', core === 'xray' ? 'shadowsocks' : 'ss'],
    )
  }
})
test('JSON profiles and YAML import server fields only', () => {
  const profile = {
    remarks: 'One',
    outbounds: [Feeds.convert(Feeds.fromLink(vless, 'xray'), 'xray'), { protocol: 'freedom' }],
    routing: { rules: [{ outboundTag: 'direct' }] },
  }
  const rows = Feeds.parse(JSON.stringify([profile]), 'mihomo').nodes
  assert.equal(rows.length, 1)
  assert.equal(rows[0].tag, 'One')
  const data =
    'proxies:\n  - name: NYC\n    type: trojan\n    port: 443\n    server: one.example.org\n    sni: two.example.org\n    password: test\nrules:\n  - MATCH,DIRECT\n'
  const output = Feeds.convert(Feeds.parse(data, 'xray').nodes[0], 'xray')
  assert.equal(output.streamSettings.security, 'tls')
  assert.equal(output.streamSettings.tlsSettings.serverName, 'two.example.org')
  assert.equal(output.rules, undefined)
  for (const s of ['<html>', 'bad://data', 'proxies: []', pqv, 'ss://a:b@host:300?plugin=test'])
    assert.throws(() => Feeds.parse(s, 'mihomo'))
})
