"use strict";
const xrFile = (kind) => files.xray.find((f) => f.includes(kind));
let xrConnections = [],
  xrSources = [];
function xrAddress(node) {
  const endpoint =
    node.settings?.vnext?.[0] ||
    node.settings?.servers?.[0] ||
    node.settings ||
    {};
  return endpoint.address
    ? endpoint.address + ":" + (endpoint.port || "—")
    : "";
}
const xrService = (node) =>
  ["freedom", "blackhole", "dns", "loopback"].includes(node.protocol);
function xrSwitchRules(text, connection, nodes, groups) {
  const rules = parseJSON(text).routing?.rules || [];
  let count = 0;
  rules.forEach((rule, i) => {
    if (
      !(rule.outboundTag && nodes.has(rule.outboundTag)) &&
      !(rule.balancerTag && groups.has(rule.balancerTag))
    )
      return;
    if (
      connection.kind === "pool"
        ? rule.balancerTag === connection.tag && !rule.outboundTag
        : rule.outboundTag === connection.tag && !rule.balancerTag
    )
      return;
    const next = { ...rule };
    delete next.outboundTag;
    delete next.balancerTag;
    next[connection.kind === "pool" ? "balancerTag" : "outboundTag"] =
      connection.tag;
    text = jsonEdit(text, ["routing", "rules", i], next);
    count++;
  });
  return { text, count };
}
async function refreshXrayConnections(token) {
  try {
    const live = await api("xrayConnectionStatus");
    const docs = [];
    for (const name of files.xray) {
      const text =
        name === file
          ? draft
          : (await api("read", { core: "xray", file: name })).text;
      if (token !== renderID) return;
      docs.push({ name, config: parseJSON(text) });
    }
    if (token !== renderID || !$("xrConnections")) return;
    xrConnections = docs.flatMap(({ name, config }) => [
      ...(config.outbounds || [])
        .filter((n) => n.tag && !xrService(n))
        .map((n) => ({
          kind: "server",
          tag: n.tag,
          file: name,
          detail: [n.protocol, n.streamSettings?.network]
            .filter(Boolean)
            .join(" · "),
          address: xrAddress(n),
        })),
      ...(config.routing?.balancers || []).map((n) => ({
        kind: "pool",
        tag: n.tag,
        file: name,
        detail: n.strategy?.type || "random",
      })),
    ]);
    const rules = docs.flatMap(({ config }) => config.routing?.rules || []);
    $("xrConnections").innerHTML =
      ["server", "pool"]
        .map(
          (kind) =>
            `<h3>${kind === "server" ? "Серверы" : "Балансировщики"}</h3>` +
            (xrConnections
              .map((n, i) => {
                if (n.kind !== kind) return "";
                const used = rules.filter(
                  (r) =>
                    r[kind === "pool" ? "balancerTag" : "outboundTag"] ===
                    n.tag,
                ).length;
                const applied = used && live.applied && !isDirty();
                const label = used
                  ? isDirty()
                    ? "Изменение в черновике"
                    : applied
                      ? "Активен в Xray"
                      : "Готов к применению"
                  : "Добавлен, но не используется";
                return `<div class="xrConnection ${applied ? "xrApplied" : used ? "xrPending" : ""}"><div><b>${esc(n.tag)}</b><small>${esc(n.address || n.detail)}</small>${n.address ? "<small>" + esc(n.detail) + "</small>" : ""}<span class="xrConnectionStatus">${label}</span></div>${btn("xConnection:" + i, "", applied ? "Активен" : used ? "Сделать активным" : "Переключить", applied ? "small" : "small primary", applied || state.trial ? "disabled" : "")}</div>`;
              })
              .join("") || '<p class="muted">Пока нет</p>'),
        )
        .join("") +
      '<h3>Подписки</h3><div id="xrSources">Загрузка…</div><small>«Сделать активным» автоматически направляет текущие прокси-правила через выбранный сервер, сохраняет конфигурацию и перезапускает Xray. Вручную создавать правила не нужно.</small>';
    try {
      const sources = [
        ...feedMemory.values(),
        ...(state.demo ? [] : await api("feedList")),
      ];
      if (token !== renderID || !$("xrSources")) return;
      xrSources = [...new Map(sources.map((s) => [s.id, s])).values()];
      $("xrSources").innerHTML =
        xrSources
          .map(
            (s, i) =>
              `<div class="geoRow"><div>${esc(s.name || "Подписка")}</div>${btn("xFeed:" + i, "", "Серверы", "small")}</div>`,
          )
          .join("") || '<p class="muted">Нет подписок</p>';
    } catch (e) {
      if (token === renderID && $("xrSources"))
        $("xrSources").textContent = e.message;
    }
  } catch (e) {
    if (token === renderID && $("xrConnections"))
      $("xrConnections").textContent = e.message;
  }
}
async function selectXrayConnection(index) {
  const connection = xrConnections[index],
    token = renderID;
  if (!connection) return;
  if (isDirty())
    throw Error(
      "Сначала сохраните или отмените изменения в редакторе, затем выберите подключение.",
    );
  const live = await api("xrayConnectionStatus");
  const docs = [];
  for (const name of files.xray) {
    const doc = await api("read", { core: "xray", file: name });
    if (token !== renderID) return;
    docs.push({ ...doc, file: name, config: parseJSON(doc.text) });
  }
  if (token !== renderID) return;
  const nodes = new Set(
    docs.flatMap((d) =>
      (d.config.outbounds || []).filter((n) => !xrService(n)).map((n) => n.tag),
    ),
  );
  const groups = new Set(
    docs.flatMap((d) => (d.config.routing?.balancers || []).map((n) => n.tag)),
  );
  if (!(connection.kind === "pool" ? groups : nodes).has(connection.tag))
    throw Error("Подключение удалено. Обновите список.");
  const changes = docs
    .map((d) => ({ ...d, ...xrSwitchRules(d.text, connection, nodes, groups) }))
    .filter((d) => d.count);
  if (!changes.length) {
    const assigned = docs.find((d) =>
      d.config.routing?.rules?.some(
        (r) =>
          r[connection.kind === "pool" ? "balancerTag" : "outboundTag"] ===
          connection.tag,
      ),
    );
    if (!assigned)
      throw Error(
        "Нет прокси-правил для переключения. Настройте их в разделе «Маршрутизация».",
      );
    changes.push({ ...assigned, count: 0 });
  }
  if (changes.length > 1)
    throw Error(
      "Прокси-правила находятся в нескольких файлах. Измените их в разделе «Маршрутизация».",
    );
  const change = changes[0];
  dialog(
    "Переключить на «" + connection.tag + "»?",
    `<p>Панель проверит конфигурацию, создаст резервную копию при изменении файла, сохранит выбор и перезапустит Xray.</p><p>Все текущие прокси-правила будут использовать это подключение. Прямые подключения и блокировки сохранятся.</p><small>Текущие соединения прервутся. При ошибке запуска панель восстановит прежний файл и попробует запустить Xray снова.</small>`,
    "Переключить и применить",
    async () => {
      if (token !== renderID || isDirty() || busy)
        throw Error("Повторно выберите подключение.");
      busy = true;
      notifyDirty();
      let result;
      try {
        result = await api("applyXrayConnection", {
          core: "xray",
          file: change.file,
          text: change.text,
          revision: change.revision,
          source: live.signature,
        });
      } finally {
        busy = false;
        if (page === "xray" && token === renderID) await openFile(file);
        notifyDirty();
      }
      await refresh(true);
      toast(result.message);
    },
  );
}
function quickXraySubscription() {
  dialog(
    'Добавить сервер из подписки',
    '<label>Ссылка подписки или конфиг узла<input id="xrFeedURL" type="text" autocomplete="off" placeholder="https://… или vless://…" spellcheck="false" required></label><p class="hint">Принимаются HTTPS-подписки и одиночные VLESS, VMess, Trojan или Shadowsocks. После выбора сервер попадёт в outbounds и routing, затем Xray перезапустится с откатом при ошибке.</p>',
    'Разобрать',
    async () => {
      const url = $('xrFeedURL').value.trim().replace(/\\([:.])/g, '$1')
      let response = null
      let parsed
      if (/^https:\/\//i.test(url)) {
        response = await api('feedFetch', { url, core: 'xray' })
        parsed = Feeds.parse(response.text, 'xray')
      } else if (/^(vless|vmess|trojan|ss):\/\//i.test(url)) {
        parsed = Feeds.parse(url, 'xray')
      } else {
        throw Error('Введите HTTPS-ссылку или конфиг vless://, vmess://, trojan://, ss://')
      }
      if (!parsed.nodes.length) throw Error('В подписке не найдено поддерживаемых серверов')
      setTimeout(() => chooseQuickXrayNode(parsed, response, url), 0)
    },
  )
}
function chooseQuickXrayNode(parsed, response, url) {
  const opts = parsed.nodes.map((n, i) => [String(i), `${n.tag} · ${n.address}:${n.port}`])
  dialog(
    'Выберите сервер из подписки',
    `<label>Сервер<select id="xrFeedNode">${optionsHTML(opts, '0')}</select></label><p class="hint">После сохранения сервер останется в списке подписок. Текущий прокси-маршрут будет направлен через него автоматически.</p>`,
    'Сохранить и применить',
    async () => {
      const n = parsed.nodes[Number($('xrFeedNode').value)]
      if (response && url) {
        await api('feedSave', { url, name: response.name || new URL(url).hostname, text: response.text, usage: response.usage })
      }
      const live = await api('xrayConnectionStatus')
      const outFile = xrFile('outbounds'), routeFile = xrFile('routing')
      if (!outFile || !routeFile) throw Error('Не найдены outbounds или routing')
      const outDoc = await api('read', { core: 'xray', file: outFile })
      const routeDoc = await api('read', { core: 'xray', file: routeFile })
      const outRoot = parseJSON(outDoc.text), routeRoot = parseJSON(routeDoc.text), value = Feeds.convert(n, 'xray')
      const list = Array.isArray(outRoot.outbounds) ? outRoot.outbounds : []
      const idx = list.findIndex((o) => o.tag === n.tag || (xrAddress(o) === `${n.address}:${n.port}` && !xrService(o)))
      const outText = jsonEdit(outDoc.text, ['outbounds', idx < 0 ? -1 : idx], value)
      const tags = new Set(list.filter((o) => !xrService(o) && o.tag).map((o) => o.tag))
      const rules = routeRoot.routing?.rules || []
      let routeText = routeDoc.text, changed = 0
      rules.forEach((rule, i) => {
        if (!rule.outboundTag || !tags.has(rule.outboundTag)) return
        routeText = jsonEdit(routeText, ['routing', 'rules', i], { ...rule, outboundTag: value.tag })
        changed++
      })
      if (!changed) throw Error('В routing нет правила, направленного через прокси-сервер')
      const result = await api('applyXrayBundle', { core: 'xray', file: outFile, text: outText, revision: outDoc.revision, source: live.signature, pair: { file: routeFile, text: routeText, revision: routeDoc.revision } })
      await refresh(true)
      toast(result.message)
      await openFile(file)
    },
  )
}
function xrBox(title, ico, html, open = true) {
  return `<details class="card xrBox" ${open ? "open" : ""}><summary>${icon(ico)}${title}${icon("chevron-down", 16)}</summary><div>${html}</div></details>`;
}
async function mountXray(token) {
  const card = $("view").querySelector(".edit");
  const wrap = document.createElement("div");
  wrap.className = "xrLayout";
  card.before(wrap);
  const pane = document.createElement("div");
  pane.className = "xrMain";
  wrap.append(pane);
  while (wrap.nextElementSibling) pane.append(wrap.nextElementSibling);
  const rail = document.createElement("div");
  rail.className = "xrTools";
  wrap.append(rail);
  rail.innerHTML =
    xrBox(
      "Прокси-серверы",
      "server",
      `<div id="xrConnections">Загрузка…</div><div class="actions">${btn("xQuickFeed", "cloud-download", "Вставить ссылку", "small")}${btn("xStudio", "link", "Управление серверами", "small")}${btn("xConnections", "refresh-cw", "Обновить список", "small")}</div>`,
    ) +
    xrBox(
      "Базы GeoIP и GeoSite",
      "database",
      `<div id="geoItems"></div><div class="actions">${state.trial ? "" : btn("updateGeo", "refresh-cw", "Обновить через XKeen", "small")}${ib("reloadGeo", "rotate-cw", "Проверить файлы")}</div>`,
    ) +
    xrBox(
      "Входящие подключения",
      "arrow-down-to-line",
      `<div id="inMode"></div>${btn("openIn", "file-code-2", esc(xrFile("inbounds") || "Файл не найден"), "small", xrFile("inbounds") ? "" : "disabled")}`,
    ) +
    xrBox(
      "Сценарии маршрутизации",
      "route",
      `<p>Два личных профиля для файла ${esc(xrFile("routing") || "routing.json")}.</p><select id="profile" aria-label="Сценарий"><option value="normal">Обычный</option><option value="mobile">Мобильный white-list</option></select><div class="actions">${btn("saveProfile", "save", "Запомнить", "small")}${btn("loadProfile", "arrow-down", "В редактор", "small")}</div><small>Профили используют ваши правила. Перед первой загрузкой запомните каждый вариант.</small>`,
    ) +
    xrBox(
      "Бэкапы Xray",
      "database-backup",
      `<div id="xrBackups"></div>${btn("go:backups", "", "Все резервные копии " + icon("arrow-right", 14), "link")}`,
      false,
    );
  editor.refresh();
  await refreshXrayConnections(token);
  if (token !== renderID) return;
  await refreshGeo();
  if (token !== renderID) return;
  const inbound = xrFile("inbounds");
  if (inbound) {
    try {
      const text =
        inbound === file
          ? draft
          : (await api("read", { core: "xray", file: inbound })).text;
      if (token !== renderID) return;
      const rules = parseJSON(text).inbounds || [];
      const r = rules.find((i) => i.tag === "redirect"),
        t = rules.find((i) => i.tag === "tproxy");
      const current = t && r ? "hybrid" : r ? "redirect" : t ? "tproxy" : "";
      $("inMode").innerHTML = `<div class="modes">${[
        ["hybrid", "Hybrid", "TCP через Redirect, UDP через TProxy"],
        ["tproxy", "TProxy", "TCP и UDP через TProxy"],
        ["redirect", "Redirect", "Только TCP"],
      ]
        .map(
          ([key, title, d]) =>
            `<label class="checkRow"><input name="imode" type="radio" value="${key}" ${current === key ? "checked" : ""}><span>${title}<small>${d}</small></span></label>`,
        )
        .join("")}</div>
   <div class="between"><small>Порт</small><input type="number" id="inPort" min="1" max="65535" value="${Number(t?.port || r?.port || 61219)}"></div>${btn("changeMode", "pencil", "Подготовить изменения", "small")}`;
    } catch (e) {
      if ($("inMode")) $("inMode").textContent = e.message;
    }
  }
  const backups = await api("backups");
  if (token !== renderID) return;
  $("xrBackups").innerHTML =
    backups
      .filter((b) => b.Core === "xray")
      .slice(0, 4)
      .map((b) => `<p>${esc(b.File)}<small>${date(b.T)}</small></p>`)
      .join("") || "<p>Нет копий</p>";
}
async function refreshGeo() {
  const list = await api("geo");
  if ($("geoItems"))
    $("geoItems").innerHTML =
      `<small>/opt/etc/xray/dat</small>` +
      (list
        .map(
          (it) =>
            `<div class="geoRow"><div>${esc(it.name)}<small>${date(it.time)}</small></div><b>${bytes(it.size)}</b></div>`,
        )
        .join("") || "<p>Файлы .dat не найдены</p>");
}
function makeInbounds(text, mode, port) {
  const arr = parseJSON(text).inbounds;
  if (!Array.isArray(arr)) throw Error("В файле нет списка inbounds");
  const next = [];
  for (const tag of ["redirect", "tproxy"]) {
    const old = arr.filter((r) => r.tag === tag);
    if (
      old.length > 1 ||
      old.some((r) => !["dokodemo-door", "tunnel"].includes(r.protocol))
    )
      throw Error("Нестандартные входы. Измените их вручную.");
    if (mode !== "hybrid" && mode !== tag) continue;
    const obj = old[0] || {
      tag,
      protocol: "dokodemo-door",
      sniffing: {
        enabled: true,
        routeOnly: true,
        destOverride: ["http", "tls"],
      },
    };
    obj.port = port;
    obj.settings = {
      ...obj.settings,
      followRedirect: true,
      network:
        tag === "redirect" ? "tcp" : mode === "hybrid" ? "udp" : "tcp,udp",
    };
    if (tag === "tproxy")
      obj.streamSettings = {
        ...obj.streamSettings,
        sockopt: { ...obj.streamSettings?.sockopt, tproxy: "tproxy" },
      };
    next.push(obj);
  }
  return jsonEdit(
    text,
    ["inbounds"],
    [...next, ...arr.filter((r) => !["redirect", "tproxy"].includes(r.tag))],
  );
}
async function xrayAction(a, arg) {
  const inbound = xrFile("inbounds"),
    routing = xrFile("routing");
  switch (a) {
    case "xQuickFeed":
      quickXraySubscription();
      break;
    case "xConnections":
      await refreshXrayConnections(renderID);
      break;
    case "xConnection":
      await selectXrayConnection(Number(arg));
      break;
    case "xFeed": {
      const source = xrSources[Number(arg)];
      if (!source || !canLeave()) return;
      editCore = "xray";
      await go("subscriptions");
      if (page === "subscriptions") await openFeed(source.id);
      break;
    }
    case "xStudio":
      editCore = "xray";
      await go("nodes");
      break;
    case "openIn":
      if (canLeave()) await openFile(inbound);
      break;
    case "reloadGeo":
      await refreshGeo();
      break;
    case "updateGeo":
      dialog(
        "Обновить геобазы?",
        state.demo
          ? "В демоверсии обновление имитируется."
          : "Будет выполнена команда xkeen -ug. Набор баз и источники загрузки заданы в XKeen. Обновление может перезапустить службу.",
        "Обновить",
        async () => {
          const r = await api("geoUpdate");
          await refreshGeo();
          toast(r.message);
          if (r.detail)
            setTimeout(
              () => dialog("Ответ XKeen", "<pre>" + esc(r.detail) + "</pre>"),
              80,
            );
        },
      );
      break;
    case "changeMode": {
      const mode = document.querySelector('[name="imode"]:checked')?.value,
        port = Number($("inPort").value);
      if (!mode || !Number.isInteger(port) || port < 1 || port > 65535)
        throw Error("Укажите режим и порт от 1 до 65535");
      if (file !== inbound) {
        if (!canLeave()) return;
        await openFile(inbound);
      }
      const changed = makeInbounds(draft, mode, port);
      dialog(
        "Подготовить входящие подключения?",
        `<p>Режим ${esc(mode)}, порт ${port}. Записи redirect и tproxy будут пересобраны. Другие входы сохранятся. Проверьте правила, ссылающиеся на удаляемый тег.</p><pre>${esc(changed)}</pre>`,
        "В редактор",
        () => {
          editor.setValue(changed);
          toast("Изменения в черновике. Проверьте файл перед записью.");
        },
      );
      break;
    }
    case "saveProfile":
    case "loadProfile": {
      if (!routing) throw Error("Не найден файл routing");
      const id = $("profile").value,
        label = $("profile").selectedOptions[0].text;
      if (a === "saveProfile") {
        const text =
          file === routing
            ? draft
            : (await api("read", { core: "xray", file: routing })).text;
        if (!parseJSON(text).routing) throw Error("В файле нет routing");
        dialog(
          "Запомнить профиль «" + label + "»?",
          `Снимок ${esc(routing)} заменит предыдущую версию этого профиля. Рабочий файл останется без изменений.`,
          "Запомнить",
          async () => {
            await api("profileSave", { id, file: routing, text });
            toast("Профиль сохранён");
          },
        );
      } else {
        if (!canLeave()) return;
        const r = await api("profileGet", { id, file: routing });
        if (file !== routing) await openFile(routing);
        $("profile").value = id;
        editor.setValue(r.text);
        toast("Профиль загружен в редактор");
      }
      break;
    }
  }
}
