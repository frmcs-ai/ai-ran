/* Source control contract: docs/live-log-control.md. No optimistic acknowledgments. */
(() => {
  'use strict';
  const $ = id => document.getElementById(id), levels = ['OFF','ERROR','WARN','INFO','DEBUG'];
  let state, draft, csrf = '', busy = false, dirty = false, timer;
  function element(tag, text, cls) { const n = document.createElement(tag); if (text !== undefined) n.textContent = text; if (cls) n.className = cls; return n; }
  function policyLevel(p, name) { if (p.level.toUpperCase() === 'OFF') return 'OFF (component disabled)'; for (let n = name; n; n = n.includes('.') ? n.slice(0,n.lastIndexOf('.')) : '') if (p.modules?.[n]) return `${p.modules[n]} (${n})`; return `${p.level} (component)`; }
  async function request(path, options) { const r = await fetch(path,{credentials:'same-origin',cache:'no-store',...options}); if (!r.ok) throw new Error(await r.text()); return r.json(); }
  function feedback(text, error = false) { $('feedback').textContent = text; $('feedback').className = error ? 'error' : 'ok'; }
  function buttons() { for (const mode of ['temporary','persist','restore']) $(mode).disabled = busy || !csrf || !state; $('refresh').disabled = busy; $('set-all').disabled = busy || !state; }
  // One level for everything: every engine's component level, no module overrides left behind.
  function setAll(level) { if (!state) return; for (const e of state.engines) draft[e.name] = {level, modules:{}}; dirty = true; render(); }
  function render() {
    $('module-suggestions').replaceChildren(...[...new Set(state.engines.flatMap(e=>e.modules))].sort().map(name=>{const option=element('option');option.value=name;return option;}));
    $('title').textContent = `${state.instance} · Log control`;
    $('identity').textContent = `${state.role} · process ${state.process} · acknowledged runtime revision ${state.revision} · startup revision ${state.config_revision}`;
    $('expiry').textContent = state.expires_at.startsWith('0001-') ? 'Configured policy active; no temporary override.' : `Temporary override expires ${state.expires_at}. Effective state refreshes automatically when there are no unapplied edits.`;
    $('limits').textContent = `Maximum temporary duration: ${state.max_override_duration}. Changes require a maintenance lease and reason.`;
    $('engines').replaceChildren();
    for (const engine of state.engines) {
      const box = element('section'), head = element('h2', `${engine.name.toUpperCase()} source engine`), global = select(draft[engine.name].level, false);
      global.setAttribute('aria-label', `${engine.name} component level`);
      global.addEventListener('change', () => { for (const e of state.engines) if (e.level_path === engine.level_path) draft[e.name].level = global.value; dirty = true; render(); });
      const bar = element('div', undefined, 'actions'); bar.append(head, element('span','Component level'), global, element('span',`Configured ${engine.configured.level} · effective ${engine.effective.level}`,'muted')); box.append(bar);
      const wrap = element('div', undefined, 'scroll'), table = element('table', undefined, 'log-policy-table'), thead = element('thead'), tr = element('tr');
      for (const label of ['Layer','Module','Configured','Effective at source','Requested override']) { const th = element('th',label); th.scope = 'col'; tr.append(th); } thead.append(tr); table.append(thead);
      const groups = new Map();
      for (const name of engine.modules) {
        const layer = name.split('.')[0];
        if (!groups.has(layer)) groups.set(layer, []);
        groups.get(layer).push(name);
      }
      for (const [layer, names] of groups) {
        const body = element('tbody'); body.dataset.layer = layer;
        // Only registered controls are rendered; a missing layer policy is not invented.
        names.sort((a,b) => a === layer ? -1 : b === layer ? 1 : a.localeCompare(b));
        for (const name of names) {
          const row = element('tr', undefined, name.includes('.') ? '' : 'layer'); row.dataset.module = name;
          const chosen = select(draft[engine.name].modules[name] || '', true); chosen.setAttribute('aria-label', `${engine.name} ${name} level`);
          chosen.addEventListener('change', () => { const p = draft[engine.name]; for (const key of Object.keys(p.modules)) if (key === name || key.startsWith(name + '.')) delete p.modules[key]; if (chosen.value) p.modules[name] = chosen.value; dirty = true; render(); });
          const cell = element('td'); cell.append(chosen);
          const module = element('td', name === layer ? 'Layer policy' : name.slice(layer.length + 1), 'log-module-cell'); module.title = name;
          row.append(module,element('td',policyLevel(engine.configured,name)),element('td',policyLevel(engine.effective,name)),cell); body.append(row);
        }
        table.append(body);
      }
      wrap.append(table); box.append(wrap); $('engines').append(box);
    }
    filter(); $('audit').replaceChildren();
    for (const a of state.audit) { const row = element('tr'), cell = element('td'), details = element('details'), summary = element('summary',a.reason); details.append(summary,element('pre',JSON.stringify({before:a.before,after:a.after,error:a.error},null,2))); cell.append(details); row.append(element('td',a.at),element('td',a.operator),element('td',`${a.mode} · ${a.status}`),cell); $('audit').append(row); }
    buttons();
  }
  function select(value, inherit) { const s = element('select'); if (inherit) { const o = element('option','Inherit'); o.value = ''; s.append(o); } for (const l of levels) { const o = element('option',l); o.value = l; s.append(o); } s.value = value.toUpperCase(); return s; }
  function filter() {
    const term = $('filter').value.trim().toLowerCase();
    for (const group of document.querySelectorAll('tbody[data-layer]')) {
      group.querySelector('.log-layer-cell')?.remove();
      const visible = [];
      for (const row of group.querySelectorAll('[data-module]')) {
        row.hidden = !row.dataset.module.toLowerCase().includes(term);
        if (!row.hidden) visible.push(row);
      }
      group.hidden = visible.length === 0;
      if (visible.length) {
        // Anchor the layer to the first visible module even when its policy row is filtered out.
        const cell = element('th', group.dataset.layer, 'log-layer-cell');
        cell.scope = 'rowgroup'; cell.rowSpan = visible.length; visible[0].prepend(cell);
      }
    }
  }
  async function load() {
    busy = true; buttons();
    try {
      const fresh = await request('state'); state = fresh;
      draft = Object.fromEntries(state.engines.map(e => [e.name,structuredClone(e.effective)])); dirty = false;
      try { csrf = (await request('../api/v1/operation-token')).csrf; $('lease').textContent = 'Active component maintenance lease. Changes require an explicit action below.'; }
      catch { csrf = ''; $('lease').replaceChildren(element('span','Read-only: ')); const a = element('a','Acquire a component maintenance lease'); a.href = '../'; $('lease').append(a); }
      render(); feedback(state.last_error || 'Component state acknowledged.', !!state.last_error);
    } catch (e) { csrf = ''; feedback(`State unavailable; controls disabled. ${e.message}`, true); }
    finally { busy = false; buttons(); schedule(); }
  }
  async function apply(mode) {
    if (busy || !csrf || !state) return;
    if (!$('reason').value.trim()) { feedback('A change reason is required.',true); $('reason').focus(); return; }
    busy = true; buttons(); feedback('Waiting for component acknowledgment…');
    try {
      state = await request('apply',{method:'POST',headers:{'Content-Type':'application/json','X-CSRF-Token':csrf},body:JSON.stringify({process:state.process,revision:state.revision,config_revision:state.config_revision,mode,duration:$('duration').value,reason:$('reason').value,engines:draft})});
      draft = Object.fromEntries(state.engines.map(e=>[e.name,structuredClone(e.effective)])); dirty = false; render(); feedback(`Component acknowledged revision ${state.revision}. ${mode === 'persist' ? 'Applied and persisted in the startup configuration.' : mode === 'temporary' ? 'Temporary override active.' : 'Configured policy restored.'}`);
    } catch (e) { feedback(`No successful acknowledgment: ${e.message}\nRefresh actual state before retrying.`,true); csrf = ''; }
    finally { busy = false; buttons(); schedule(); }
  }
  function schedule() { clearTimeout(timer); if (state?.refresh_interval_ms > 0) timer = setTimeout(() => { if (!busy && !dirty) load(); else { feedback('Unapplied edits: automatic refresh paused; apply or refresh to discard.'); schedule(); } },state.refresh_interval_ms); }
  $('filter').addEventListener('input',filter);
  $('set-all').addEventListener('click',()=>setAll($('all-level').value));
  $('refresh').addEventListener('click',()=>{if (!dirty || confirm('Discard unapplied edits and refresh?')) load();});
  for (const mode of ['temporary','persist','restore']) $(mode).addEventListener('click',()=>apply(mode));
  load();
})();
