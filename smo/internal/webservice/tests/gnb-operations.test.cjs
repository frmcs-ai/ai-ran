// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "../static/gnb-operations.js"), "utf8");
const component = (name, role) => ({name, role, scope:"gnb", status:"healthy", healthy:true,
  latency:1000000, last_poll_at:"2026-08-30T12:00:00Z", logs:[], kpis:[], faults:[]});

async function harness(scopedComponent = "", rows = [component("du-1", "o-du")], entries) {
  const nodes = new Map();
  const node = (id) => {
    const classes = new Set();
    const item = {innerHTML:"", textContent:"", value:"", defaultValue:"", open:false, options:[], dataset:{}, listeners:{}, attributes:{}, values:new Map(),
      setAttribute:(name, value) => { item.attributes[name] = value; },
      replaceChildren:(...children) => { item.options = children; item.value = children[0]?.value || ""; },
      add:(option) => item.options.push(option),
      querySelectorAll:() => [],
      contains:() => true, scrollIntoView:() => {},
      showModal:() => { item.open = true; }, focus:() => { item.focused = true; },
      classList:{add:(v) => classes.add(v), remove:(v) => classes.delete(v),
        toggle:(v, enabled) => enabled ? classes.add(v) : classes.delete(v), contains:(v) => classes.has(v)},
      addEventListener:(name, callback) => { item.listeners[name] = callback; }};
    nodes.set(id, item);
    return item;
  };
  const root = node("operations");
  const sortButtons = ["sequence", "time", "radio", "level", "component", "entity", "message"].map((key) => {
    const button = node(`sort-${key}`), header = node(`header-${key}`), indicator = node(`indicator-${key}`);
    button.dataset.logSort = key; button.disabled = true;
    button.closest = () => header; button.querySelector = () => indicator;
    return button;
  });
  root.querySelectorAll = () => sortButtons;
  root.querySelector = (selector) => nodes.get(`sort-${selector.match(/data-log-sort="([^"]+)"/)?.[1]}`) || null;
  node("ops-log-sort-status");
  const base = scopedComponent ? `/gnb/12347/components/${scopedComponent}` : "/gnb/12347";
  root.dataset = {gnbId:"12347", componentId:scopedComponent, componentBase:"/gnb/12347/components",
    endpoint:base+"/operations.json", logsEndpoint:base+"/logs.json", refreshMs:"1000"};
  for (const id of ["ops-refresh", "ops-total", "ops-healthy", "ops-health-total", "ops-fault-count",
    "ops-kpi-body", "ops-fault-body", "ops-log-body", "ops-log-filters", "ops-log-error", "ops-refresh-error",
    "ops-ue-body", "ops-interface-body", "ops-connection-map", "ops-connection-count", "ops-connection-warning",
    "ops-connection-evidence", "ops-connection-fields", "ops-log-pause"]) node(id);
  for (const field of ["layer", "module", "role"]) node(`ops-log-${field}`);
  const rnti = node("ops-log-rnti"); rnti.dataset.logSuggestion = "rnti";
  node("ops-log-values-rnti"); node("ops-log-hint-rnti");
  const additional = node("ops-log-additional-filters"), query = node("ops-log-query"), limit = node("ops-log-limit");
  limit.value = limit.defaultValue = "10";
  additional.querySelectorAll = () => [rnti, query, limit];
  node("ops-log-additional-count");
  nodes.get("ops-log-filters").querySelectorAll = () => [rnti];
  if (!scopedComponent) node("ops-log-component");
  if (!scopedComponent) { node("ops-component-tabs"); node("ops-component-panels"); }
  const requests = [], tasks = [];
  const facets = {components:[scopedComponent || "du-1"], layers:["f1ap", "rrc"],
    modules_by_layer:{f1ap:["f1ap.setup"], rrc:["rrc.fsm", "rrc.security"]},
    configured_modules_by_layer:{rrc:["rrc.security"]}, values:{rnti:["0x1234"]}};
  let fetchOverride;
  let currentEntries = entries ?? [{at:"2026-08-30T12:00:00Z", level:"INFO", component:scopedComponent || "du-1",
    layer:"f1ap", module:"f1ap.setup", message:"selected-record"}];
  const context = {
    document:{getElementById:(id) => nodes.get(id) || null, createElement:() => {
      let value = "";
      return {set textContent(v) { value = v; }, get innerHTML() { return value.replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;"); }};
    }},
    window:{setInterval:() => 1, clearTimeout:() => {}, setTimeout:(fn) => { tasks.push(fn); return 1; }},
    URLSearchParams,
    Option:class { constructor(text, value) { this.text = text; this.value = value; } },
    FormData:class { constructor(form) { this.form = form; } entries() { return this.form.values.entries(); } },
    fetch:async (url) => {
      requests.push(url);
      if (fetchOverride) return fetchOverride(url);
      return {ok:true, json:async () => url.includes("/logs.json") ? {
        schema_version:"mmt.gnb.logs/v2", gnb_id:"12347", facets,
        entries:currentEntries,
      } : {schema_version:"mmt.gnb.operations/v2", gnb_id:"12347", components:rows, relationships:[]}};
    },
  };
  vm.runInNewContext(source, context);
  await new Promise(setImmediate);
  const initialRequests = requests.splice(0);
  return {nodes, requests, initialRequests, tasks, facets, setEntries:(next) => {currentEntries = next;}, setFetch:(fn) => {fetchOverride = fn;}, refresh:() => nodes.get("ops-refresh").listeners.click()};
}

test("refresh preserves actual navigation links and new-tab actions for every component", async () => {
  const h = await harness("", [component("cp-1", "o-cu-cp"), component("up-1", "o-cu-up"), component("du-1", "o-du")]);
  await h.refresh();
  const tabs = h.nodes.get("ops-component-tabs").innerHTML;
  assert.ok(!tabs.includes("<button"));
  for (const id of ["cp-1", "up-1", "du-1"]) assert.ok(tabs.includes(`href="/gnb/12347/components/${id}"`));
  assert.ok(h.nodes.get("ops-component-panels").innerHTML.includes('target="_blank" rel="noopener noreferrer"'));
  assert.equal(h.nodes.get("ops-refresh").title, "");
});

test("protocol message details preserve stream zero without creating a healthy connection", async () => {
  const record = {at:"2026-08-30T12:00:00Z",level:"DEBUG",component:"cp-1",layer:"ngap",module:"ngap.transport",message:"queued",
    message_context:{interface:"ng",from:"CU-CP",to:"AMF",procedure:"NGSetup",stage:"queued",outcome:"initiating-message",
      local_endpoint:"192.0.2.1:38412",remote_endpoint:"192.0.2.2:38412",stream:0,bytes:56}};
  const cp = component("cp-1","o-cu-cp"); cp.logs=[record];
  const h = await harness("cp-1",[cp],[record]);
  await h.refresh();
  const row=h.nodes.get("ops-log-body").innerHTML;
  // The live tail no longer carries an interface/association column: the row
  // is the record's own message, and the context stays in the stored record.
  assert.ok(row.includes("queued"));
  assert.ok(!row.includes("data-log-context"));
  assert.ok(h.nodes.get("ops-connection-map").innerHTML.includes("No association evidence"));
});

test("component refresh and Clear use the component-specific log endpoint", async () => {
  const h = await harness("du-1");
  h.nodes.get("ops-log-filters").values.set("level", "INFO");
  await h.refresh();
  assert.ok(h.requests.includes("/gnb/12347/components/du-1/logs.json?level=INFO"));
  h.nodes.get("ops-log-filters").values.clear();
  h.nodes.get("ops-log-filters").listeners.reset();
  await h.tasks.shift()();
  assert.equal(h.requests.at(-1), "/gnb/12347/components/du-1/logs.json?");
  assert.ok(h.nodes.get("ops-log-body").innerHTML.includes("selected-record"));
  assert.ok(h.nodes.get("ops-refresh-error").classList.contains("d-none"));
  assert.equal(h.nodes.get("ops-refresh").title, "");
});

test("a mismatched component response fails visibly without rendering foreign telemetry", async () => {
  const h = await harness("du-1", [component("cp-1", "o-cu-cp")]);
  await h.refresh();
  assert.ok(h.nodes.get("ops-refresh-error").textContent.includes("does not match this workspace scope"));
  assert.equal(h.nodes.get("ops-log-body").innerHTML, "");
  assert.equal(h.requests.length, 1);
});

test("null signal lists remain contract errors and preserve the displayed snapshot", async () => {
  for (const field of ["logs", "kpis", "faults"]) {
    const row = component("cp-1", "o-cu-cp");
    const h = await harness("cp-1", [row]);
    await h.refresh();
    const previous = h.nodes.get("ops-log-body").innerHTML;
    row[field] = null;
    await h.refresh();
    assert.ok(h.nodes.get("ops-refresh-error").textContent.includes("missing signal arrays"));
    assert.ok(h.nodes.get("ops-refresh-error").textContent.includes("snapshots may be stale"));
    assert.equal(h.nodes.get("ops-log-body").innerHTML, previous);
    row[field] = [];
    await h.refresh();
    assert.ok(h.nodes.get("ops-refresh-error").classList.contains("d-none"));
  }
});

test("initial render loads scoped choices; layer changes narrow modules and expose observed IDs", async () => {
  const h = await harness("du-1");
  assert.ok(h.initialRequests.includes("/gnb/12347/components/du-1/logs.json?"));
  assert.deepEqual(h.nodes.get("ops-log-layer").options.map((o) => o.value), ["", "f1ap", "rrc"]);
  assert.deepEqual(h.nodes.get("ops-log-values-rnti").options.map((o) => o.value), ["0x1234"]);
  h.nodes.get("ops-log-module").value = "f1ap.setup";
  h.nodes.get("ops-log-layer").value = "rrc";
  h.nodes.get("ops-log-layer").listeners.change();
  assert.deepEqual(h.nodes.get("ops-log-module").options.map((o) => o.value), ["", "rrc.fsm", "rrc.security"]);
  assert.equal(h.nodes.get("ops-log-module").value, "");
});

test("refresh preserves a selected module when retention expires and never invents IDs", async () => {
  const h = await harness("du-1");
  h.nodes.get("ops-log-module").value = "rrc.fsm";
  h.facets.modules_by_layer.rrc = ["rrc.security"];
  h.facets.values.rnti = [];
  await h.refresh();
  assert.equal(h.nodes.get("ops-log-module").value, "rrc.fsm");
  assert.equal(h.nodes.get("ops-log-values-rnti").options.length, 0);
  assert.equal(h.nodes.get("ops-log-hint-rnti").textContent, "Not observed in this scope");
});

test("a slow previous filter response cannot overwrite the latest filter choices or rows", async () => {
  const h = await harness("du-1");
  const pending = [];
  h.setFetch((url) => new Promise((resolve) => pending.push({url, resolve})));
  const form = h.nodes.get("ops-log-filters");
  form.values.set("layer", "rrc"); form.listeners.change();
  const older = h.tasks.shift()();
  form.values.set("layer", "f1ap"); form.listeners.change();
  const newer = h.tasks.shift()();
  const response = (message) => ({ok:true, json:async () => ({schema_version:"mmt.gnb.logs/v2", gnb_id:"12347", facets:h.facets,
    entries:[{component:"du-1", level:"INFO", at:"2026-08-30T12:00:00Z", message}]})});
  pending[1].resolve(response("newest-filter")); await newer;
  pending[0].resolve(response("stale-filter")); await older;
  assert.ok(h.nodes.get("ops-log-body").innerHTML.includes("newest-filter"));
  assert.ok(!h.nodes.get("ops-log-body").innerHTML.includes("stale-filter"));
});

test("collapsed additional filters stay active, show a count, and clear without opening", async () => {
  const h = await harness("du-1");
  const details = h.nodes.get("ops-log-additional-filters"), badge = h.nodes.get("ops-log-additional-count");
  const form = h.nodes.get("ops-log-filters"), rnti = h.nodes.get("ops-log-rnti");
  assert.equal(details.open, false);
  assert.ok(badge.classList.contains("d-none")); // default row limit is not an active restriction
  details.open = true;
  rnti.value = "0x1234"; form.values.set("rnti", rnti.value);
  form.listeners.change(); await h.tasks.shift()();
  assert.equal(badge.textContent, "1 active");
  details.open = false;
  await h.refresh();
  assert.equal(details.open, false);
  assert.equal(rnti.value, "0x1234");
  assert.ok(h.requests.at(-1).includes("rnti=0x1234"));
  h.nodes.get("ops-log-limit").value = "20";
  await h.refresh();
  assert.equal(badge.textContent, "2 active");
  rnti.value = ""; h.nodes.get("ops-log-limit").value = "10"; form.values.clear();
  form.listeners.reset(); await h.tasks.shift()();
  assert.equal(details.open, false);
  assert.ok(badge.classList.contains("d-none"));
  assert.ok(!h.requests.at(-1).includes("rnti="));
});

const record = (message, fields = {}) => ({message, component:"du-1", role:"o-du", level:"INFO",
  at:"2026-08-30T12:00:00Z", sequence:1, layer:"f1ap", module:"f1ap.setup", ...fields});
const displayedMessages = (h) => [...h.nodes.get("ops-log-body").innerHTML.matchAll(/<td class="ops-message">(.*?)<\/td>/g)].map((match) => match[1]);
const clickSort = (h, key) => h.nodes.get(`sort-${key}`).listeners.click();

test("component, layer and module stay inline in combined and dedicated live log rows", async () => {
  for (const scope of ["", "cp-1", "up-1", "du-1"]) {
    const name = scope || "cp-1", row = component(name, "o-cu-cp");
    const h = await harness(scope, [row], [record("single-line source", {component:name, layer:"rrc", module:"rrc.fsm"})]);
    for (let refresh = 0; refresh < 2; refresh++) {
      const html = h.nodes.get("ops-log-body").innerHTML;
      const cell = html.match(/<td class="ops-log-source text-nowrap">(.*?)<\/td>/)?.[1];
      assert.ok(cell, "source cell must prevent wrapping");
      assert.ok(!/<(?:div|br)\b/.test(cell), "source must not contain block lines");
      assert.equal(cell.replace(/<[^>]*>/g, ""), `${name} / rrc / rrc.fsm`);
      await h.refresh();
    }
  }
});

const associationRecord = (state = "connected", fields = {}, extra = {}) => record("association evidence", {
  association:{interface:"f1-c", state, event:"association-state", transport:"sctp", peer_node:"reported-du", ...fields}, ...extra,
});

test("every live log cell stays inline, with one absent-context dash and all populated fields retained", async () => {
  const plain = record("[netconf] sess #12 user=smo-netconf opened");
  const rich = associationRecord("connected", {procedure:"F1Setup", local_endpoint:"local:1", remote_endpoint:"remote:2",
    association_id:"0", ppid:"62", streams:"8"}, {message:"first line\nsecond <line>", run_id:"run-1", correlation_id:"corr-1", sfn:"640", slot:"8",
    entity:{ue_id:"test-ue", rnti:"0x1234", cell_id:"0", cu_ue_f1ap_id:"1", du_ue_f1ap_id:"2", ran_ue_ngap_id:"3", pdu_session_id:"4", srb_id:"1", drb_id:"5"}});
  for (const entry of [plain, rich]) {
    const h = await harness("du-1", [component("du-1", "o-du")], [entry]);
    for (let refresh = 0; refresh < 2; refresh++) {
      const html = h.nodes.get("ops-log-body").innerHTML;
      assert.ok(!/<(?:div|br|p|pre)\b/.test(html), "records cannot contain block line breaks");
      const cells = [...html.matchAll(/<td\b[^>]*>([\s\S]*?)<\/td>/g)].map((m) => m[1]);
      assert.equal(cells.length, 7);
      assert.equal(cells[0], String(entry.sequence), "the component's record sequence leads the row");
      if (entry === plain) {
        assert.equal(cells[2], "", "no radio time is an empty cell, never a guess");
        assert.equal(cells[5].replace(/<[^>]*>/g, ""), "-");
      }
      else {
        assert.equal(cells[2], "640/8", "the record's own SFN/slot");
        for (const value of ["UE test-ue", "RNTI 0x1234", "cell 0", "CU-F1 1", "DU-F1 2", "NGAP 3", "PDU 4", "SRB 1", "DRB 5"]) assert.ok(html.includes(value), value);
        assert.equal(cells[6], "first line\nsecond &lt;line&gt;", "CSS, not data mutation, handles message line breaks");
      }
      await h.refresh();
    }
  }
  const css = fs.readFileSync(path.join(__dirname, "../static/style.css"), "utf8");
  assert.match(css, /\.ops-log-table th, \.ops-log-table td\s*\{[^}]*white-space:\s*nowrap;/);
});

test("UE and association rows remain inline after refresh without dropping identities", async () => {
  for (const identity of [{cu_ue_f1ap_id:"22"}, {ue_id:"test-ue", rnti:"0x1234", cell_id:"0", cu_ue_f1ap_id:"22", du_ue_f1ap_id:"23", ran_ue_ngap_id:"24", pdu_session_id:"1", srb_id:"2", drb_id:"3"}]) {
    const row = component("du-1", "o-du");
    row.logs = [associationRecord("connected", {peer_node:"cu-cp-1", association_id:"9", procedure:"F1Setup", event:"setup-complete"}, {entity:identity})];
    const h = await harness("du-1", [row]);
    for (let n = 0; n < 2; n++) {
      for (const [id, cells] of [["ops-ue-body",6], ["ops-interface-body",8]]) {
        const html = h.nodes.get(id).innerHTML;
        assert.ok(!/<(?:div|br|p|pre)\b/.test(html), id);
        assert.equal((html.match(/<td\b/g)||[]).length,cells);
      }
      assert.match(h.nodes.get("ops-ue-body").innerHTML,/CU-F1 22 · DU-F1 .* · NGAP /);
      assert.match(h.nodes.get("ops-ue-body").innerHTML,/PDU .* · SRB .* · DRB /);
      for (const value of Object.values(identity)) assert.ok(h.nodes.get("ops-ue-body").innerHTML.includes(value));
      await h.refresh();
    }
  }
  const css = fs.readFileSync(path.join(__dirname,"../static/style.css"),"utf8");
  assert.match(css,/\.ops-table-scroll > \.table\s*\{[^}]*width: max-content/);
  assert.match(css,/\.ops-table-scroll > \.table td\s*\{[^}]*white-space: nowrap/);
});

const connectionKeys = (h) => [...h.nodes.get("ops-connection-map").innerHTML.matchAll(/data-connection-key="([^"]+)"/g)].map((m) => m[1]);
const selectConnection = (h, key) => h.nodes.get("ops-connection-map").listeners.click({target:{closest:() => ({dataset:{connectionKey:key}})}});

test("connection blocks use only reported peers and states; empty reporters never invent connections", async () => {
  const row = component("du-1", "o-du"), empty = component("up-1", "o-cu-up");
  row.logs = [associationRecord(), associationRecord("connecting", {interface:"e2", peer_node:"reported-ric"}),
    associationRecord("down", {interface:"nfapi-p5", peer_node:"reported-pnf"}),
    associationRecord("listening", {interface:"other", peer_node:"", remote_endpoint:""})];
  const h = await harness("", [row, empty]);
  const html = h.nodes.get("ops-connection-map").innerHTML;
  for (const tone of ["connected", "connecting", "down", "unknown"]) assert.ok(html.includes(`connection-${tone}`));
  assert.ok(html.includes("Unidentified peer"));
  assert.ok(html.includes("Endpoint not reported"));
  assert.ok(html.includes("No association evidence in the retained window"));
  assert.equal(connectionKeys(h).length, 4);
  assert.equal(h.nodes.get("ops-connection-count").textContent, "4 observed associations · 2 reporting components");
  assert.ok(h.nodes.get("ops-connection-evidence").classList.contains("d-none"));
  const none = await harness("", []);
  assert.ok(none.nodes.get("ops-connection-map").innerHTML.includes("No CU/DU components"));
});

test("association selection orders actual instants and sequences, keeping runs and sockets separate", async () => {
  const row = component("du-1", "o-du");
  row.logs = [associationRecord("connected", {}, {at:"2026-08-30T12:00:00Z"}),
    associationRecord("down", {}, {at:"2026-08-30T17:30:00.000000001+05:30"}),
    associationRecord("connecting", {}, {at:"2026-08-30T12:00:00.000000001Z", sequence:2}),
    associationRecord("down", {local_endpoint:"local-a"}),
    associationRecord("down", {local_endpoint:"local-b"}),
    associationRecord("down", {}, {run_id:"previous-run"}),
    associationRecord("down", {association_id:"0"})];
  const h = await harness("du-1", [row]);
  assert.equal(connectionKeys(h).length, 5);
  assert.ok(!h.nodes.get("ops-connection-map").innerHTML.includes("Reported: connected"));
  assert.equal((h.nodes.get("ops-interface-body").innerHTML.match(/<tr>/g) || []).length, 5);
  assert.ok(h.nodes.get("ops-connection-map").innerHTML.includes("Reported: connecting"));
});

test("selected connection evidence survives refresh, escapes telemetry and reports retention expiry", async () => {
  const row = component("du-1", "o-du");
  row.logs = [associationRecord("connected", {peer_node:'<img src=x onerror="bad()">', association_id:"0", ppid:"62", streams:"8"},
    {message:"<script>bad()</script>", run_id:"run-1", correlation_id:"correlation-1"})];
  const h = await harness("du-1", [row]);
  const key = connectionKeys(h)[0];
  selectConnection(h, key);
  assert.ok(!h.nodes.get("ops-connection-evidence").classList.contains("d-none"));
  let html = h.nodes.get("ops-connection-fields").innerHTML;
  assert.ok(html.includes("&lt;script&gt;bad()&lt;/script&gt;"));
  assert.ok(!h.nodes.get("ops-connection-map").innerHTML.includes("<img"));
  for (const text of ["run-1", "correlation-1", ">62<", ">8<", ">0<"]) assert.ok(html.includes(text));
  row.logs[0].association.state = "down";
  await h.refresh();
  assert.ok(h.nodes.get("ops-connection-map").innerHTML.includes('aria-pressed="true"'));
  assert.ok(h.nodes.get("ops-connection-fields").innerHTML.includes("<dd>down</dd>"));
  row.logs = [];
  await h.refresh();
  html = h.nodes.get("ops-connection-fields").innerHTML;
  assert.ok(html.includes("no longer in this retained snapshot"));
  assert.ok(!html.includes("<dd>down</dd>"));
});

test("unavailable reporting and failed refresh gray retained links, then recover without fabricating down", async () => {
  const row = component("du-1", "o-du"); row.logs = [associationRecord()];
  const h = await harness("du-1", [row]);
  row.status = "unreachable"; row.healthy = false;
  await h.refresh();
  assert.ok(h.nodes.get("ops-connection-map").innerHTML.includes("connection-stale"));
  assert.ok(h.nodes.get("ops-connection-map").innerHTML.includes("Last-known: connected"));
  assert.ok(!h.nodes.get("ops-connection-warning").classList.contains("d-none"));
  assert.ok(!h.nodes.get("ops-connection-map").innerHTML.includes("connection-connected"));
  row.status = "healthy"; row.healthy = true;
  h.setFetch(async () => { throw new Error("offline"); });
  await h.refresh();
  assert.ok(h.nodes.get("ops-connection-warning").textContent.includes("Snapshot refresh failed"));
  h.setFetch(undefined);
  await h.refresh();
  assert.ok(h.nodes.get("ops-connection-warning").classList.contains("d-none"));
  assert.ok(h.nodes.get("ops-connection-map").innerHTML.includes("connection-connected"));
});

test("operations refresh cannot overlap and overwrite the latest association snapshot", async () => {
  const row = component("du-1", "o-du"), h = await harness("du-1", [row]);
  let resolve;
  h.setFetch(() => new Promise((done) => {resolve = done;}));
  const first = h.refresh();
  await h.refresh();
  assert.equal(h.requests.length, 1);
  resolve({ok:false, status:503, statusText:"unavailable"});
  await first;
  assert.ok(h.nodes.get("ops-connection-warning").textContent.includes("Snapshot refresh failed"));
});

test("Seq defaults highest-first (ring-entry order); Time sorts with nanosecond precision, timezones, sequence ties and direction toggle", async () => {
  const rows = [record("early", {at:"2026-08-30T12:00:00.123000001Z", sequence:99}),
    record("late-1", {at:"2026-08-30T17:30:00.123000002+05:30", sequence:1}),
    record("late-2", {at:"2026-08-30T12:00:00.123000002Z", sequence:2}), record("missing", {at:null, sequence:3})];
  const h = await harness("du-1", undefined, rows);
  // A record stamped earlier in its thread but sequenced later by the ring sorts by its sequence, not its time.
  assert.deepEqual(displayedMessages(h), ["early", "missing", "late-2", "late-1"]);
  assert.equal(h.nodes.get("header-sequence").attributes["aria-sort"], "descending");
  assert.equal(h.nodes.get("header-time").attributes["aria-sort"], "none");
  clickSort(h, "time");
  assert.deepEqual(displayedMessages(h), ["late-2", "late-1", "early", "missing"]);
  assert.equal(h.nodes.get("header-time").attributes["aria-sort"], "descending");
  clickSort(h, "time");
  assert.deepEqual(displayedMessages(h), ["early", "late-1", "late-2", "missing"]);
  assert.equal(h.nodes.get("header-time").attributes["aria-sort"], "ascending");
  assert.equal(h.requests.length, 0); // header clicks only reorder the displayed window
  assert.equal(rows[0].message, "early"); // sorting never mutates the supplied response
});

test("Level sorts by severity; equal levels prefer newest time; live refresh retains the chosen sort", async () => {
  const h = await harness("du-1", undefined, [record("debug", {level:"DEBUG"}), record("warn-old", {level:"WARN"}),
    record("info"), record("error", {level:"ERROR"}), record("warn-new", {level:"WARN", at:"2026-08-30T12:01:00Z"})]);
  clickSort(h, "level");
  assert.deepEqual(displayedMessages(h), ["error", "warn-new", "warn-old", "info", "debug"]);
  await h.refresh();
  assert.deepEqual(displayedMessages(h), ["error", "warn-new", "warn-old", "info", "debug"]);
  assert.equal(h.nodes.get("header-time").attributes["aria-sort"], "none");
  assert.equal(h.nodes.get("header-level").attributes["aria-sort"], "descending");
  clickSort(h, "level");
  assert.deepEqual(displayedMessages(h), ["debug", "info", "warn-new", "warn-old", "error"]);
  clickSort(h, "time");
  assert.equal(h.nodes.get("header-time").attributes["aria-sort"], "descending");
});

test("all compound columns use natural structured ordering, preserve missing values last and toggle", async () => {
  const cases = {
    component:[{component:"du-2", layer:"rlc", module:"rlc.2"}, {component:"du-10", layer:"mac", module:"mac.1"}],
    entity:[{entity:{rnti:"0x0009"}}, {entity:{rnti:"0x0010"}}],
  };
  for (const [column, fields] of Object.entries(cases)) {
    const h = await harness("", undefined, [record("larger", fields[1]), record("smaller", fields[0])]);
    clickSort(h, column); assert.deepEqual(displayedMessages(h), ["smaller", "larger"], column);
    clickSort(h, column); assert.deepEqual(displayedMessages(h), ["larger", "smaller"], column);
  }
  // SFN/Slot orders numerically (slot 9 before slot 10, frame before slot) and starts with the latest slot.
  const radio = await harness("", undefined, [record("larger", {sfn:"10", slot:"1"}), record("smaller", {sfn:"2", slot:"9"}), record("missing")]);
  clickSort(radio, "radio"); assert.deepEqual(displayedMessages(radio), ["larger", "smaller", "missing"]);
  clickSort(radio, "radio"); assert.deepEqual(displayedMessages(radio), ["smaller", "larger", "missing"]);
  const h = await harness("du-1", undefined, [record("large", {entity:{ran_ue_ngap_id:"9007199254740993"}}),
    record("small", {entity:{ran_ue_ngap_id:"9007199254740992"}}), record("missing")]);
  clickSort(h, "entity"); assert.deepEqual(displayedMessages(h), ["small", "large", "missing"]);
  clickSort(h, "entity"); assert.deepEqual(displayedMessages(h), ["large", "small", "missing"]);
});

test("Message sorts naturally; sort survives filters, collapsed controls and empty responses", async () => {
  const h = await harness("du-1", undefined, [record("message-10"), record("message-2")]);
  clickSort(h, "message"); assert.deepEqual(displayedMessages(h), ["message-2", "message-10"]);
  clickSort(h, "message"); assert.deepEqual(displayedMessages(h), ["message-10", "message-2"]);
  h.setEntries([]); await h.refresh();
  assert.ok(h.nodes.get("ops-log-body").innerHTML.includes("No gNB log records"));
  assert.equal(h.nodes.get("header-message").attributes["aria-sort"], "descending");
  h.setEntries([record("message-2"), record("message-10")]);
  h.nodes.get("ops-log-filters").listeners.reset(); await h.tasks.shift()();
  assert.deepEqual(displayedMessages(h), ["message-10", "message-2"]);
  assert.equal(h.nodes.get("ops-log-additional-filters").open, false);
});
