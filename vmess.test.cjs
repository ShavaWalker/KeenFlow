const test = require('node:test')
const assert = require('node:assert/strict')
global.window = {}
require('./web/vendor/codecs.js')
global.codecs = window.codecs
global.VLESS = require('./web/vless.js')
const Feeds = require('./web/feed-codec.js')
const profile = {
  add: 'demo.example.org',
  host: '',
  id: '00000000-0000-4000-8000-000000000001',
  net: 'httpupgrade',
  path: '/demo/test',
  port: 80,
  ps: 'Demo',
  scy: 'auto',
  tls: 'none',
  type: 'none',
  v: '2',
}
const base = Buffer.from(JSON.stringify(profile, null, 2)).toString('base64')
test('VMess HTTPUpgrade without TLS in direct and profile formats', () => {
  for (const data of [
    'vmess\\://' + base,
    'vmess://' + base,
    'direct name | vmess\\://' + base,
    base,
    JSON.stringify(profile),
  ]) {
    for (const core of ['xray', 'mihomo']) {
      const n = Feeds.parse(data, core).nodes[0]
      assert.equal(n.net, 'httpupgrade')
      assert.equal(n.kind, 'vmess')
      assert.equal(n.port, 80)
      assert.equal(n.sec, 'none')
      assert.equal(n.cipher, 'auto')
      const out = Feeds.convert(n, core)
      if (core === 'mihomo') {
        assert.equal(out.network, 'ws')
        assert.equal(out['ws-opts']['v2ray-http-upgrade'], true)
        assert.equal(out['ws-opts'].path, profile.path)
        assert.equal(out.tls, false)
        assert.equal(out.uuid, profile.id)
      } else {
        assert.equal(out.streamSettings.network, 'httpupgrade')
        assert.equal(out.streamSettings.httpupgradeSettings.path, profile.path)
        assert.equal(out.settings.vnext[0].users[0].security, 'auto')
        assert.equal(out.settings.vnext[0].users[0].id, profile.id)
      }
      assert.equal(Feeds.parse(JSON.stringify(out), core).nodes[0].net, n.net)
    }
  }
})
