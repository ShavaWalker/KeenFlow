const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");
const path = require("node:path");
function context() {
  const c = vm.createContext({ window: {} });
  for (const f of ["vendor/codecs.js", "config.js", "studio.js", "xray.js"]) {
    vm.runInContext(fs.readFileSync(path.join(__dirname, "web", f), "utf8"), c);
    if (f === "vendor/codecs.js") c.codecs = c.window.codecs;
  }
  return c;
}
const input = `{
  // Keep the user's routing policy
  "routing": {"domainStrategy":"IPIfNonMatch", "rules": [
    {"domain":["example.org"],"outboundTag":"main"},
    {"ip":["geoip:private"],"outboundTag":"direct"},
    {"network":"udp","port":"443","outboundTag":"block"},
    {"inboundTag":["socks"],"balancerTag":"pool"},
    {"outboundTag":"custom-service"}
  ], "balancers":[{"tag":"pool","selector":["main","reserve"]}]}
}`;
test("switch server/pool both ways preserves bypass, blocks, conditions and JSONC", () => {
  const c = context();
  const nodes = new Set(["main", "reserve"]),
    groups = new Set(["pool"]);
  for (const connection of [
    { kind: "server", tag: "reserve" },
    { kind: "pool", tag: "pool" },
  ]) {
    const r = c.xrSwitchRules(input, connection, nodes, groups);
    const parsed = c.parseJSON(r.text),
      original = c.parseJSON(input);
    assert.equal(r.count, connection.kind === "server" ? 2 : 1);
    assert.ok(r.text.includes("// Keep the user"));
    for (const i of [1, 2, 4])
      assert.deepEqual(parsed.routing.rules[i], original.routing.rules[i]);
    assert.deepEqual(parsed.routing.balancers, original.routing.balancers);
    for (const i of [0, 3]) {
      assert.equal(
        parsed.routing.rules[i][
          connection.kind === "pool" ? "balancerTag" : "outboundTag"
        ],
        connection.tag,
      );
      assert.equal(
        parsed.routing.rules[i][
          connection.kind === "pool" ? "outboundTag" : "balancerTag"
        ],
        undefined,
      );
    }
    assert.equal(c.xrSwitchRules(r.text, connection, nodes, groups).count, 0);
  }
});
test("catalog includes all config fragments and subscription sources, escapes labels", async () => {
  const c = context(),
    elements = { xrConnections: {}, xrSources: {} };
  c.$ = (id) => elements[id];
  c.esc = (s) => String(s).replaceAll("<", "&lt;").replaceAll(">", "&gt;");
  c.btn = (a, i, label) => `<button data-action="${a}">${label}</button>`;
  c.renderID = 1;
  c.state = { demo: false };
  c.feedMemory = new Map();
  c.api = async (op, args) =>
    op === "xrayConnectionStatus"
      ? { applied: false, signature: "test" }
      : op === "feedList"
        ? [{ id: "s", name: "<subscription>" }]
        : {
            text: JSON.stringify(
              args.file === "nodes.json"
                ? {
                    outbounds: [
                      { tag: "<server>", protocol: "vless" },
                      { tag: "direct", protocol: "freedom" },
                    ],
                  }
                : {
                    routing: {
                      balancers: [
                        { tag: "pool", strategy: { type: "leastPing" } },
                      ],
                      rules: [{ outboundTag: "<server>" }],
                    },
                  },
            ),
          };
  vm.runInContext(`files = {xray:['nodes.json','routes.json']}; file='';`, c);
  const api = c.api;
  let reading = false;
  c.api = async (op, args) => {
    if (op !== "read") return api(op, args);
    assert.equal(reading, false, "config API rejects overlapping reads");
    reading = true;
    await new Promise(setImmediate);
    try {
      return await api(op, args);
    } finally {
      reading = false;
    }
  };
  await c.refreshXrayConnections(1);
  assert.match(elements.xrConnections.innerHTML, /&lt;server&gt;/);
  assert.match(elements.xrConnections.innerHTML, /Готов к применению/);
  assert.match(elements.xrConnections.innerHTML, /leastPing/);
  assert.doesNotMatch(elements.xrConnections.innerHTML, /direct/);
  assert.match(elements.xrSources.innerHTML, /&lt;subscription&gt;/);
  assert.match(elements.xrSources.innerHTML, /xFeed:0/);
});
