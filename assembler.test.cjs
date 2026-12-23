const test = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const vm = require('node:vm')
const path = require('node:path')

const context = vm.createContext({})
vm.runInContext(fs.readFileSync(path.join(__dirname, 'web/assembler.js'), 'utf8'), context)
const assembler = vm.runInContext('ConfigAssembler', context)
const plain = (v) => JSON.parse(JSON.stringify(v))

test('Xray selects sections, adds legacy servers and routes through a measured pool', () => {
  const parts = [
    { key: 'log', value: { loglevel: 'warning' } },
    { key: 'outbounds', value: [{ tag: 'direct', protocol: 'freedom' }] },
    { key: 'routing', value: { rules: [{ type: 'field', outboundTag: 'direct', network: 'tcp,udp' }] } },
  ]
  const node = { tag: 'server-a', protocol: 'vless', settings: { address: 'example.org', port: 443, id: 'id', encryption: 'none' } }
  const root = plain(assembler.build({
    core: 'xray', parts, nodes: [node], legacy: true,
    group: { name: 'auto', members: ['server-a'], url: 'https://example.org/check', interval: 30 },
    domains: ['test.example'], target: { name: 'auto', kind: 'group' }, fallback: true,
  }))
  assert.equal(root.outbounds[1].settings.vnext[0].users[0].id, 'id')
  assert.deepEqual(root.routing.rules[0], { type: 'field', domain: ['domain:test.example'], balancerTag: 'auto' })
  assert.equal(root.routing.rules[1].balancerTag, 'auto')
  assert.deepEqual(root.observatory.subjectSelector, ['server-a'])
  assert.equal(parts[2].value.rules[0].outboundTag, 'direct')
  assert.equal(node.settings.address, 'example.org')
})

test('Mihomo creates groups and routes while preserving existing rules', () => {
  const root = plain(assembler.build({
    core: 'mihomo',
    parts: [{ key: 'rules', value: ['DOMAIN,local.example,DIRECT', 'MATCH,DIRECT'] }],
    nodes: [{ name: 'one', type: 'ss', server: 'example.org', port: 443 }],
    group: { name: 'fast', members: ['one'], url: 'https://example.org/check', interval: 60 },
    domains: ['test.example'], target: { name: 'fast', kind: 'group' }, fallback: true,
  }))
  assert.equal(root.proxies[0].name, 'one')
  assert.deepEqual(root['proxy-groups'][0].proxies, ['one'])
  assert.deepEqual(root.rules, ['DOMAIN-SUFFIX,test.example,fast', 'DOMAIN,local.example,DIRECT', 'MATCH,fast'])
})

test('conflicts, missing targets and ambiguous Xray selectors are rejected', () => {
  assert.throws(() => assembler.build({ core: 'xray', parts: [
    { key: 'log', value: { loglevel: 'info' } },
    { key: 'log', value: { loglevel: 'warning' } },
  ] }), /Конфликт/)
  assert.throws(() => assembler.build({ core: 'mihomo', parts: [], domains: ['test.example'], target: { name: 'missing', kind: 'proxy' } }), /выход/)
  assert.throws(() => assembler.build({ core: 'xray', parts: [
    { key: 'outbounds', value: [{ tag: 'a', protocol: 'vless' }, { tag: 'abc', protocol: 'vless' }] },
  ], group: { name: 'auto', members: ['a'], url: 'https://example.org', interval: 30 } }), /Префикс/)
  assert.throws(() => assembler.build({ core: 'xray', parts: [
    { key: 'outbounds', value: [{ tag: 'a' }, { tag: 'a' }] },
  ] }), /Повторяются/)
})

test('Xray supports native strategies, explicit fallback and optional socket marks', () => {
  const parts = [{ key: 'outbounds', value: [
    { tag: 'proxy', protocol: 'vless' },
    { tag: 'direct', protocol: 'freedom' },
    { tag: 'block', protocol: 'blackhole' },
  ] }]
  const root = plain(assembler.build({ core: 'xray', parts, mark: 255,
    group: { name: 'auto', type: 'roundRobin', members: ['proxy'], fallback: 'direct',
      url: 'https://example.org/check', interval: 60 },
  }))
  assert.equal(root.outbounds[0].streamSettings.sockopt.mark, 255)
  assert.equal(root.outbounds[1].streamSettings.sockopt.mark, 255)
  assert.equal(root.outbounds[2].streamSettings, undefined)
  assert.equal(root.routing.balancers[0].strategy.type, 'roundRobin')
  assert.equal(root.routing.balancers[0].fallbackTag, 'direct')
  assert.equal(parts[0].value[0].streamSettings, undefined)
  assert.throws(() => assembler.build({ core: 'xray', parts, mark: -1 }), /метка/)
})

test('Mihomo links providers to native group types and preserves existing providers', () => {
  const root = plain(assembler.build({ core: 'mihomo', mark: 123,
    parts: [{ key: 'proxy-providers', value: { old: { type: 'file', path: './providers/keenflow-1.yaml' } } }],
    providers: [{ name: 'sub', url: 'https://example.org/sub', checkURL: 'https://example.org/check', interval: 300 }],
    group: { name: 'manual', type: 'select', members: [], providers: ['old', 'sub'] },
    domains: ['example.org'], target: { name: 'manual', kind: 'group' },
  }))
  assert.equal(root['routing-mark'], 123)
  assert.equal(root['proxy-providers'].sub.path, './providers/keenflow-2.yaml')
  assert.equal(root['proxy-providers'].sub['health-check'].interval, 300)
  assert.deepEqual(root['proxy-groups'][0], { name: 'manual', type: 'select', use: ['old', 'sub'] })
  assert.deepEqual(root.rules, ['DOMAIN-SUFFIX,example.org,manual'])
  assert.throws(() => assembler.build({ core: 'mihomo', parts: [],
    providers: [{ name: 'sub', url: 'http://example.org', checkURL: 'https://example.org', interval: 30 }],
  }), /HTTPS/)
})
