// Live trace: interface switches, one running message window (Wireshark-style
// columns), an in-place sequence chart of the shown messages, and Save as pcap.
// Rows arrive over SSE from the SMO, which tails the components' own recordings.
(() => {
  "use strict";
  const root = document.getElementById("live-trace");
  if (!root) return;
  const gnb = root.dataset.gnb;
  const enabled = root.dataset.enabled === "true";
  const maxRows = Math.max(100, Number(root.dataset.maxRows) || 2000);
  const $ = (id) => document.getElementById(id);
  const base = "/gnb/" + encodeURIComponent(gnb) + "/trace";
  const state = { rows: [], seen: new Set(), first: null, counter: 0, source: null, filter: "", interfaces: [], view: "messages", busy: new Set(), paused: false };
  // Filter help: chips built from the enabled interfaces' decoder protocols,
  // the messages actually seen (their own display filters, sent by the SMO
  // with each row), a fixed list of everyday expressions, and the field the
  // operator selected in the packet details. Nothing here is a capture policy.
  const help = { catalog: null, messages: new Map(), field: null };
  const COMMON_FILTERS = [
    ["signalling only", "f1ap || e1ap || ngap || e2ap || xnap"],
    ["RRC", "nr-rrc"], ["NAS", "nas-5gs"], ["GTP-U", "gtp"],
    ["nFAPI only", "oai_l1_p5 || oai_l1_p7"],
    ["hide SLOT.indication", "!(oai_l1_p7.message_name == \"SLOT.indication\")"],
    ["bad P7 checksum", "oai_l1_p7.checksum_status == \"bad\""],
    ["nFAPI TLV tag 0x0100 (VNF address)", "oai_l1_p5.tlv.tag == 0x0100"],
    ["SCTP DATA only", "sctp.chunk_type == 0"],
    ["malformed", "_ws.malformed"], ["any expert info", "_ws.expert"],
    ["frames over 200 bytes", "frame.len > 200"]
  ];

  const text = (tag, content, cls) => { const e = document.createElement(tag); if (cls) e.className = cls; if (content !== undefined) e.textContent = content; return e; };
  const setStatus = (id, message, warn) => { const e = $(id); e.textContent = message || ""; e.classList.toggle("text-warning", !!warn); };

  // ── interfaces ───────────────────────────────────────────────────────
  function renderInterfaces(list) {
    state.interfaces = list;
    const box = $("live-ifaces");
    box.replaceChildren();
    for (const i of list) {
      const key = i.component + "/" + i.stream;
      const card = text("div", undefined, "live-iface");
      card.dataset.state = i.state;
      const sw = document.createElement("button");
      sw.type = "button"; sw.className = "live-switch"; sw.setAttribute("role", "switch");
      sw.setAttribute("aria-checked", i.state === "capturing" || i.state === "starting" ? "true" : "false");
      sw.setAttribute("aria-label", (i.state === "capturing" ? "Disable " : "Enable ") + i.interface + " on " + i.component);
      sw.disabled = !enabled || !i.stream || i.state === "unavailable" || state.busy.has(key);
      sw.addEventListener("click", () => control(i, i.state === "capturing" || i.state === "starting" ? "disable" : "enable"));
      const label = text("div");
      label.append(text("div", i.interface || i.component, "live-name"));
      const peer = text("div", i.component + (i.peer ? " ↔ " + i.peer : ""), "live-peer");
      label.append(peer);
      const scope = text("div", i.capture_filter || i.error || "", "live-scope");
      scope.title = i.coverage || i.error || "";
      label.append(scope);
      card.append(sw, label, text("span", i.error && i.state !== "capturing" ? "error" : i.state, "live-state"));
      if (i.error) card.title = i.error;
      box.append(card);
    }
    const on = list.filter((i) => i.state === "capturing");
    setStatus("live-iface-status", list.length ? on.length + " of " + list.length + " interfaces capturing" : "No component exposes a capture policy for this gNB.");
    const menu = $("live-save-menu");
    menu.replaceChildren();
    for (const i of on.filter((i) => i.download)) {
      const li = text("li");
      const a = text("a", i.interface + " · " + i.component + " (" + i.capture + ")", "dropdown-item");
      a.href = i.download; a.setAttribute("download", i.capture);
      li.append(a); menu.append(li);
    }
    $("live-save").disabled = menu.children.length === 0;
    if (typeof renderHelp === "function") renderHelp();
  }

  async function loadInterfaces() {
    try {
      const r = await fetch(base + "/interfaces", { headers: { Accept: "application/json" } });
      if (!r.ok) throw new Error(await r.text());
      renderInterfaces((await r.json()).interfaces || []);
    } catch (err) {
      setStatus("live-iface-status", "Interfaces unavailable: " + err.message, true);
    }
  }

  async function control(i, action) {
    const key = i.component + "/" + i.stream;
    state.busy.add(key);
    renderInterfaces(state.interfaces);
    setStatus("live-iface-status", (action === "enable" ? "Enabling " : "Disabling ") + i.interface + " on " + i.component + "…");
    try {
      const r = await fetch(base + "/interfaces/" + encodeURIComponent(i.component) + "/" + encodeURIComponent(i.stream) + "/" + action,
        { method: "POST", headers: { "X-Protocol-Trace": "1", Accept: "application/json" } });
      if (!r.ok) throw new Error(await r.text());
      if (action === "enable" && !state.source && !state.paused) connect();
    } catch (err) {
      setStatus("live-iface-status", i.interface + ": " + err.message, true);
    } finally {
      state.busy.delete(key);
      await loadInterfaces();
    }
  }

  // ── message window ───────────────────────────────────────────────────
  function connect() {
    if (state.source) state.source.close();
    state.source = null;
    if (state.paused) { setStatus("live-status", "Paused · " + state.rows.length + " messages" + (state.filter ? " · filter " + state.filter : "")); return; }
    const url = base + "/stream.sse" + (state.filter ? "?display_filter=" + encodeURIComponent(state.filter) : "");
    const source = new EventSource(url);
    state.source = source;
    source.addEventListener("interfaces", (e) => renderInterfaces(JSON.parse(e.data)));
    source.addEventListener("packets", (e) => appendRows(JSON.parse(e.data)));
    source.addEventListener("note", (e) => { const d = JSON.parse(e.data); state.notes = (state.notes || []).concat(d.interface + " · " + d.component + ": " + d.note); setStatus("live-status", state.notes.join(" · ")); });
    source.addEventListener("error", (e) => {
      if (e.data) { const d = JSON.parse(e.data); setStatus("live-status", d.component + "/" + d.stream + ": " + d.error, true); }
      else setStatus("live-status", "Stream disconnected; reconnecting…", true);
    });
    source.onopen = () => setStatus("live-status", state.filter ? "Filter: " + state.filter : "Following enabled interfaces");
  }

  function appendRows(packets) {
    const tbody = $("live-rows");
    const scroller = $("live-messages");
    const follow = $("live-follow").checked;
    for (const p of packets) {
      if (state.seen.has(p.id)) continue;
      state.seen.add(p.id);
      const epoch = Number(p.epoch);
      if (state.first === null && Number.isFinite(epoch)) state.first = epoch;
      p.no = ++state.counter;
      p.rel = Number.isFinite(epoch) && state.first !== null ? (epoch - state.first).toFixed(6) : "";
      state.rows.push(p);
      p.tr = rowFor(p);
      tbody.append(p.tr);
      (p.filters || []).forEach((f, n) => { if (!help.messages.has(f)) help.messages.set(f, (p.messages || [])[n] || f); });
    }
    renderHelp();
    while (state.rows.length > maxRows) { const gone = state.rows.shift(); state.seen.delete(gone.id); tbody.firstElementChild && tbody.firstElementChild.remove(); }
    if (follow) scroller.scrollTop = scroller.scrollHeight;
    if (state.view === "msc") renderMSC();
    setStatus("live-status", state.rows.length + " messages" + (state.filter ? " · filter " + state.filter : ""));
  }

  function endpointCell(td, name, address) {
    td.replaceChildren();
    if (name) { td.append(text("span", name, "live-ep")); td.append(" "); }
    td.append(text("span", address || "", name ? "live-ep-addr" : ""));
    td.title = name ? name + " (" + address + ")" : address || "";
  }
  const participant = (name, address) => (name ? name + " " + (address || "") : address || "?");

  function rowFor(p) {
    const tr = document.createElement("tr");
    tr.dataset.status = p.decode_status;
    const proto = p.protocols && p.protocols.length ? p.protocols[p.protocols.length - 1].toUpperCase() : "";
    const info = (p.messages && p.messages.length ? p.messages : p.transport || []).map((m) => m.split(" · ").pop()).join(", ") || p.summary || "";
    for (const v of [p.no, p.rel, p.mac_sfn_slot || "", p.air_sfn_slot || "", p.interface + " · " + p.component, null, null, proto, p.bytes, info + (p.decode_status !== "decoded" ? " [" + p.decode_status + "]" : "")]) {
      tr.append(v === null ? text("td") : text("td", String(v)));
    }
    // Source/Destination: the component's own endpoint description
    // ("o-du-1 · MAC") next to the transport address, when it names the side.
    endpointCell(tr.children[5], p.source_name, p.source);
    endpointCell(tr.children[6], p.destination_name, p.destination);
    tr.title = "epoch " + p.epoch + " · " + p.component + " frame " + p.frame + " · " + p.capture;
    tr.addEventListener("click", () => inspect(p, tr));
    return tr;
  }

  // ── inspector: Wireshark packet details + packet bytes ────────────────
  const inspector = { hex: [], selectedLine: null, selectedNo: null };
  async function inspect(p, tr) {
    for (const r of $("live-rows").children) r.classList.remove("selected");
    tr.classList.add("selected");
    inspector.selectedNo = p.no;
    if (state.view === "msc") renderMSC();
    const q = new URLSearchParams({ component: p.component, stream: p.stream, run_id: p.run_id, capture: p.capture, frame: p.frame });
    $("live-details").replaceChildren(text("div", "Decoding frame " + p.frame + " on " + p.component + "…", "live-pane-empty"));
    $("live-bytes").replaceChildren();
    try {
      const r = await fetch(base + "/packet?" + q.toString(), { headers: { Accept: "application/json" } });
      if (!r.ok) throw new Error(await r.text());
      const result = await r.json();
      const packet = result.packet || {};
      inspector.hex = (packet.raw_hex || "").match(/.{1,2}/g) || [];
      renderBytes(-1, 0);
      if (result.detail && result.detail.protocols) renderDetails(result.detail.protocols);
      else $("live-details").replaceChildren(text("div", "Packet details unavailable: " + (result.detail_error || "no decode"), "live-pane-empty"));
    } catch (err) {
      $("live-details").replaceChildren(text("div", "Decode unavailable: " + err.message, "live-pane-empty"));
    }
  }

  // The details tree is tshark's PDML: every line is the dissector's own
  // showname, and its pos/size drive the byte highlight, like Wireshark.
  function renderDetails(protocols) {
    const box = $("live-details");
    box.replaceChildren();
    inspector.selectedLine = null;
    // Like Wireshark: every node starts collapsed; a click selects the line
    // and highlights its bytes, the twisty or a double-click expands it.
    const build = (node, depth, isProto) => {
      const hasChildren = !!(node.children && node.children.length);
      const el = text("div", undefined, "live-node" + (isProto ? " proto" : "") + (hasChildren ? " collapsed" : ""));
      const line = text("div", undefined, "live-line");
      const twisty = text("span", hasChildren ? "▸" : " ", "live-twisty");
      line.append(twisty, text("span", node.show));
      line.title = node.name + (node.size ? " · bytes " + node.pos + "–" + (node.pos + node.size - 1) : "");
      const toggle = () => { if (!hasChildren) return; el.classList.toggle("collapsed"); twisty.textContent = el.classList.contains("collapsed") ? "▸" : "▾"; };
      line.addEventListener("click", (e) => {
        e.stopPropagation();
        if (inspector.selectedLine) inspector.selectedLine.classList.remove("selected");
        inspector.selectedLine = line; line.classList.add("selected");
        renderBytes(node.pos, node.size);
        help.field = node.name && node.name.includes(".") ? { name: node.name, value: node.value } : null;
        renderHelp();
      });
      line.addEventListener("dblclick", (e) => { e.stopPropagation(); toggle(); });
      twisty.addEventListener("click", (e) => { e.stopPropagation(); toggle(); });
      el.append(line);
      if (node.children && node.children.length) {
        const kids = text("div", undefined, "live-children");
        for (const c of node.children) kids.append(build(c, depth + 1, false));
        el.append(kids);
      }
      return el;
    };
    for (const proto of protocols) box.append(build(proto, 0, true));
  }

  // Wireshark's bytes pane: offset, 16 hex bytes, ASCII; the selected
  // field's bytes are highlighted in both columns.
  function renderBytes(pos, size) {
    const box = $("live-bytes");
    box.replaceChildren();
    const bytes = inspector.hex;
    if (!bytes.length) { box.append(text("div", "Raw frame bytes unavailable.", "live-pane-empty")); return; }
    const inRange = (i) => size > 0 && i >= pos && i < pos + size;
    for (let i = 0; i < bytes.length; i += 16) {
      const line = text("div", undefined, "live-bytes-line");
      line.append(text("span", i.toString(16).padStart(4, "0"), "live-off"));
      const hex = text("span"), ascii = text("span");
      for (let j = i; j < Math.min(i + 16, bytes.length); j++) {
        const code = parseInt(bytes[j], 16);
        const ch = code >= 32 && code < 127 ? String.fromCharCode(code) : ".";
        const h = text(inRange(j) ? "mark" : "span", bytes[j] + (j === i + 7 ? "  " : " "));
        const a = text(inRange(j) ? "mark" : "span", ch);
        hex.append(h); ascii.append(a);
      }
      line.append(hex, ascii);
      box.append(line);
    }
    if (size > 0) { const first = box.children[Math.floor(pos / 16)]; if (first) first.scrollIntoView({ block: "nearest" }); }
  }

  // ── sequence chart ───────────────────────────────────────────────────
  function renderMSC() {
    const box = $("live-msc");
    const rows = state.rows;
    const participants = [];
    const index = (name) => { let i = participants.indexOf(name); if (i < 0) { participants.push(name); i = participants.length - 1; } return i; };
    for (const p of rows) { index(participant(p.source_name, p.source)); index(participant(p.destination_name, p.destination)); }
    const colW = 230, top = 40, rowH = 26, left = 40;
    const width = left * 2 + Math.max(1, participants.length) * colW;
    const height = top + 30 + rows.length * rowH + 20;
    const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
    let svg = '<svg xmlns="http://www.w3.org/2000/svg" width="' + width + '" height="' + height + '" font-family="ui-monospace,monospace" font-size="12">';
    svg += '<defs><marker id="live-arrow" markerWidth="8" markerHeight="8" refX="7" refY="4" orient="auto"><path d="M0,0 L8,4 L0,8 z" fill="#1f3a5f"/></marker></defs>';
    participants.forEach((name, i) => {
      const x = left + i * colW + colW / 2;
      svg += '<rect x="' + (x - 100) + '" y="8" width="200" height="24" rx="4" fill="#e8eef7" stroke="#1f3a5f"/><text x="' + x + '" y="24" text-anchor="middle" fill="#1f3a5f">' + esc(name) + '</text>';
      svg += '<line x1="' + x + '" y1="32" x2="' + x + '" y2="' + (height - 10) + '" stroke="#9aa8bd" stroke-dasharray="4 3"/>';
    });
    // Every arrow is a message of the list: clicking it opens the same
    // packet details and bytes as clicking the row (an invisible wide line
    // makes the arrow easy to hit; the selected one is drawn heavier).
    rows.forEach((p, n) => {
      const y = top + 30 + n * rowH;
      const a = left + index(participant(p.source_name, p.source)) * colW + colW / 2, b = left + index(participant(p.destination_name, p.destination)) * colW + colW / 2;
      const label = (p.messages && p.messages.length ? p.messages : p.transport || []).map((m) => m.split(" · ").pop()).join(", ") || p.summary || "";
      const selected = inspector.selectedNo === p.no;
      const color = selected ? "#0b7a3b" : p.decode_status === "decoded" ? "#1f3a5f" : "#a05a00";
      svg += '<g class="live-msc-msg' + (selected ? " selected" : "") + '" data-no="' + p.no + '" style="cursor:pointer">';
      if (selected) svg += '<rect x="' + (Math.min(a, b) - 4) + '" y="' + (y - 20) + '" width="' + (Math.abs(b - a) + 8) + '" height="26" rx="4" fill="#e3f4e9"/>';
      svg += '<line x1="' + a + '" y1="' + (y - 20) + '" x2="' + b + '" y2="' + (y - 20) + '" stroke="transparent" stroke-width="26"/>';
      svg += '<line x1="' + a + '" y1="' + y + '" x2="' + b + '" y2="' + y + '" stroke="' + color + '" stroke-width="' + (selected ? 3 : 1.5) + '" marker-end="url(#live-arrow)"/>';
      svg += '<text x="' + ((a + b) / 2) + '" y="' + (y - 5) + '" text-anchor="middle" fill="' + color + '"' + (selected ? ' font-weight="bold"' : "") + '>' + esc(p.no + ". " + (p.mac_sfn_slot || p.air_sfn_slot ? "[" + (p.mac_sfn_slot ? "mac " + p.mac_sfn_slot : "") + (p.mac_sfn_slot && p.air_sfn_slot ? " · " : "") + (p.air_sfn_slot ? "air " + p.air_sfn_slot : "") + "] " : "") + p.interface + " " + label) + '</text>';
      svg += "</g>";
    });
    svg += "</svg>";
    box.innerHTML = svg;
    if (!box.dataset.clickable) {
      box.dataset.clickable = "1";
      box.addEventListener("click", (e) => {
        const g = e.target.closest && e.target.closest("g[data-no]");
        if (!g) return;
        const p = state.rows.find((r) => r.no === Number(g.dataset.no));
        if (p && p.tr) inspect(p, p.tr);
      });
    }
    if ($("live-follow").checked) box.scrollTop = box.scrollHeight;
  }

  function exportMSC() {
    const lines = ["@startuml", "hide footbox", "autonumber", "title Live trace gNB " + gnb + " (captured frame observations)"];
    const alias = new Map();
    const name = (s) => { if (!alias.has(s)) { alias.set(s, "p" + alias.size); lines.push('participant "' + s + '" as ' + alias.get(s)); } return alias.get(s); };
    for (const p of state.rows) name(participant(p.source_name, p.source)), name(participant(p.destination_name, p.destination));
    for (const p of state.rows) {
      const label = (p.messages && p.messages.length ? p.messages : p.transport || []).map((m) => m.split(" · ").pop()).join(", ") || p.summary || "";
      lines.push(name(participant(p.source_name, p.source)) + " -> " + name(participant(p.destination_name, p.destination)) + " : " + p.interface + " " + label);
    }
    lines.push("@enduml");
    const blob = new Blob([lines.join("\n") + "\n"], { type: "text/plain" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob); a.download = "live-trace-gnb-" + gnb + ".puml"; a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  }

  // ── controls ─────────────────────────────────────────────────────────
  function setView(view) {
    state.view = view;
    $("live-view-messages").classList.toggle("active", view === "messages");
    $("live-view-msc").classList.toggle("active", view === "msc");
    $("live-messages").hidden = view !== "messages";
    $("live-msc").hidden = view !== "msc";
    $("live-export").hidden = view !== "msc";
    if (view === "msc") renderMSC();
  }
  function clearRows() {
    state.rows = []; state.seen = new Set(); state.first = null; state.counter = 0;
    $("live-rows").replaceChildren(); $("live-msc").replaceChildren();
    setStatus("live-status", "");
  }
  $("live-view-messages").addEventListener("click", () => setView("messages"));
  $("live-view-msc").addEventListener("click", () => setView("msc"));
  $("live-export").addEventListener("click", exportMSC);
  $("live-clear").addEventListener("click", clearRows);
  const applyFilter = () => { state.filter = $("live-filter").value.trim(); state.notes = []; clearRows(); connect(); };
  $("live-apply").addEventListener("click", applyFilter);
  $("live-filter").addEventListener("keydown", (e) => { if (e.key === "Enter") { clearTimeout(typing); applyFilter(); } });
  // The filter applies as you type (after a short pause), Apply/Enter apply at once.
  let typing = null;
  $("live-filter").addEventListener("input", () => {
    clearTimeout(typing);
    typing = setTimeout(() => { if ($("live-filter").value.trim() !== state.filter) applyFilter(); }, 700);
  });
  // Pause stops the running log (the tail is closed, so the components stop
  // decoding for this page; the captures keep recording); Resume tails again
  // and rows already shown are not repeated.
  const pauseButton = $("live-pause");
  const setPaused = (paused) => {
    state.paused = paused;
    pauseButton.textContent = paused ? "Resume" : "Pause";
    pauseButton.setAttribute("aria-pressed", paused ? "true" : "false");
    pauseButton.classList.toggle("active", paused);
    if (paused) { if (state.source) state.source.close(); state.source = null; setStatus("live-status", "Paused · " + state.rows.length + " messages" + (state.filter ? " · filter " + state.filter : "")); }
    else if (enabled) connect();
  };
  pauseButton.addEventListener("click", () => setPaused(!state.paused));
  document.addEventListener("keydown", (e) => { if (e.key === " " && e.target === document.body) { e.preventDefault(); setPaused(!state.paused); } });

  // ── filter help ──────────────────────────────────────────────────────
  const useFilter = (expr, e) => {
    const input = $("live-filter");
    const current = input.value.trim();
    if (e && e.shiftKey && current) input.value = current + " || " + expr;
    else if (e && (e.ctrlKey || e.metaKey) && current) input.value = current + " && " + expr;
    else input.value = expr;
    applyFilter();
  };
  const chip = (label, expr) => {
    const b = text("button", label, "live-chip");
    b.type = "button"; b.title = expr === label ? "" : expr;
    b.addEventListener("click", (e) => useFilter(expr, e));
    return b;
  };
  const quoteValue = (v) => (/^(0x[0-9a-f]+|-?\d+(\.\d+)?)$/i.test(v) ? v : '"' + String(v).replace(/"/g, '\\"') + '"');
  function renderHelp() {
    const proto = $("live-help-proto");
    proto.replaceChildren();
    const seen = new Set();
    const ordered = state.interfaces.slice().sort((a, b) => (b.state === "capturing") - (a.state === "capturing"));
    for (const i of ordered) {
      for (const name of (help.catalog && help.catalog.interfaces && help.catalog.interfaces[i.interface]) || []) {
        if (seen.has(name)) continue;
        seen.add(name);
        proto.append(chip(name, name));
      }
    }
    if (!seen.size) proto.append(text("span", "enable an interface", "live-help-none"));
    const msgs = $("live-help-msgs");
    msgs.replaceChildren();
    const entries = [...help.messages.entries()].sort((a, b) => a[1].localeCompare(b[1])).slice(0, 60);
    for (const [expr, label] of entries) msgs.append(chip(label.split(" · ").pop(), expr));
    if (!entries.length) msgs.append(text("span", "none yet", "live-help-none"));
    const common = $("live-help-common");
    if (!common.children.length) for (const [label, expr] of COMMON_FILTERS) common.append(chip(label, expr));
    const field = $("live-help-field");
    field.replaceChildren();
    if (help.field) {
      field.append(chip(help.field.name, help.field.name));
      if (help.field.value !== undefined && help.field.value !== "") field.append(chip(help.field.name + " == " + quoteValue(help.field.value), help.field.name + " == " + quoteValue(help.field.value)));
      field.append(chip("!" + help.field.name, "!(" + help.field.name + ")"));
    } else field.append(text("span", "click a line in the packet details", "live-help-none"));
    const list = $("trace-filter-suggestions");
    const options = [...seen].concat(entries.map((e) => e[0]), COMMON_FILTERS.map((c) => c[1]));
    list.replaceChildren(...options.map((v) => { const o = document.createElement("option"); o.value = v; return o; }));
  }
  const helpToggle = $("live-filters-toggle");
  const helpBox = $("live-filter-help");
  let helpHidden = false;
  try { helpHidden = localStorage.getItem("live-filter-help") === "hidden"; } catch (_) { /* per-viewer convenience only */ }
  const showHelp = (show) => { helpBox.hidden = !show; helpToggle.setAttribute("aria-expanded", show ? "true" : "false"); helpToggle.classList.toggle("active", show); try { localStorage.setItem("live-filter-help", show ? "shown" : "hidden"); } catch (_) { /* ignore */ } };
  showHelp(!helpHidden);
  helpToggle.addEventListener("click", () => showHelp(helpBox.hidden));
  fetch("/static/protocol-filters.json", { headers: { Accept: "application/json" } }).then((r) => (r.ok ? r.json() : null)).then((c) => { help.catalog = c; renderHelp(); }).catch(() => renderHelp());

  loadInterfaces().then(() => { if (enabled) connect(); });
})();
