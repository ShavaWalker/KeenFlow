const test = require('node:test')
const assert = require('node:assert/strict')
const V = require('./web/vless.js')
const id = '7e414721-7bc6-4169-bd22-cfd29e2a5639'
const host = 'vless://' + id + '@example.org:443'
const base = host + '?security=tls&encryption=none&'
const real =
  host +
  '?type=xhttp&security=reality&sni=example.org&pbk=' +
  'a'.repeat(43) +
  '&sid=1234&spx=%2Fabc&mode=auto&fp=firefox&path=%2Fa%2Fb%3Fv%3D1#' +
  encodeURIComponent('Мой тег')
test('XHTTP and Reality with explicit name and encoded fields', () => {
  const n = V.parse(real)
  assert.equal(n.tag, 'Мой тег')
  assert.equal(n.params.path, '/a/b?v=1')
  assert.equal(V.parse('t | ' + real).tag, 't')
  assert.equal(V.parse('t = ' + real).tag, 't')
  const x = V.convert(n, 'xray'),
    m = V.convert(n, 'mihomo')
  assert.equal(x.streamSettings.realitySettings.spiderX, '/abc')
  assert.equal(x.streamSettings.realitySettings.shortId, '1234')
  assert.equal(x.streamSettings.realitySettings.fingerprint, 'firefox')
  assert.equal(m['xhttp-opts'].path, n.params.path)
  assert.equal(m['reality-opts']['short-id'], '1234')
  assert.deepEqual(V.convert(V.parse(V.uri(V.fromProxy(x, 'xray'))), 'xray'), x)
  assert.deepEqual(V.convert(V.parse(V.uri(V.fromProxy(m, 'mihomo')), 'mihomo'), 'mihomo'), m)
})
test('IPv6, gRPC, WS, Vision and transport options', () => {
  const n = V.parse((base + 'type=grpc&serviceName=a%2Fb').replace('example.org', '[2001:db8::1]'))
  assert.equal(n.address, '2001:db8::1')
  assert.equal(V.parse(V.uri(n)).address, n.address)
  assert.equal(V.convert(n, 'xray').streamSettings.grpcSettings.serviceName, 'a/b')
  assert.equal(V.convert(n, 'mihomo')['grpc-opts']['grpc-service-name'], 'a/b')
  const ws = V.parse(base + 'type=ws&host=a.example.org&path=%2Fweb')
  assert.equal(V.convert(ws, 'mihomo')['ws-opts'].headers.Host, 'a.example.org')
  assert.equal(
    V.convert(V.parse(base + 'type=tcp&flow=xtls-rprx-vision'), 'xray').settings.vnext[0].users[0].flow,
    'xtls-rprx-vision',
  )
})
test('invalid input', () => {
  for (const bad of [
    'https://example.org',
    real.replace('sid=1234', 'sid=123'),
    base + 'type=custom',
    base + 'type=ws&flow=xtls-rprx-vision',
    real.replace(id, 'no-uuid'),
    base + 'type=tcp&type=ws',
    real.replace(':443', ':65536'),
    host + '?security=reality&pbk=bad',
  ]) {
    assert.throws(() => V.parse(bad))
  }
})
