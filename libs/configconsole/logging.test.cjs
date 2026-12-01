/* Exercise the actual browser script with a small DOM double; no production exports. */
const {test} = require('node:test');
const assert = require('node:assert/strict');
const {readFileSync} = require('node:fs');
const vm = require('node:vm');

class Element {
  constructor(tag) { this.tagName = tag; this.children = []; this.dataset = {}; this.listeners = {}; this.value = ''; this.hidden = false; this.className = ''; }
  append(...nodes) { for (const node of nodes) { node.parent = this; this.children.push(node); } }
  prepend(node) { node.parent = this; this.children.unshift(node); }
  remove() { this.parent.children = this.parent.children.filter(node => node !== this); }
  replaceChildren(...nodes) { this.children = []; this.append(...nodes); }
  setAttribute(name, value) { this[name] = value; }
  addEventListener(event, callback) { this.listeners[event] = callback; }
  querySelectorAll(selector) {
    const matches = node => selector === '[data-module]' ? 'module' in node.dataset : selector === 'tbody[data-layer]' ? node.tagName === 'tbody' && 'layer' in node.dataset : selector === '.log-layer-cell' ? node.className === 'log-layer-cell' : node.tagName === selector;
    return this.children.flatMap(node => [...(matches(node) ? [node] : []), ...node.querySelectorAll(selector)]);
  }
  querySelector(selector) { return this.querySelectorAll(selector)[0]; }
}

async function page() {
  const root = new Element('main'), ids = {};
  for (const id of ['title','identity','expiry','limits','engines','audit','temporary','persist','restore','refresh','filter','module-suggestions','feedback','lease','reason','duration','all-level','set-all']) {
    ids[id] = new Element('div'); root.append(ids[id]);
  }
  const policy = () => ({level: 'INFO', modules: {rrc: 'INFO'}});
  const state = {instance:'test', role:'o-du', process:'p', revision:0, config_revision:0, expires_at:'0001-01-01', audit:[], refresh_interval_ms:0,
    engines:[{name:'go', level_path:'log_level', modules:['rrc.fsm','ngap.setup','rrc','rrc.ccch','rrc.fsm.timer'], configured:policy(), effective:policy()},
      {name:'c', level_path:'log_level', modules:['mac','rlc'], configured:policy(), effective:policy()}]};
  const writes = [];
  vm.runInNewContext(readFileSync(__dirname + '/logging.js','utf8'), {
    document: {getElementById: id => ids[id], createElement: tag => new Element(tag), querySelectorAll: selector => root.querySelectorAll(selector)},
    structuredClone, clearTimeout, setTimeout, confirm: () => true,
    fetch: async (path, options) => { if (options?.body) writes.push(JSON.parse(options.body)); return {ok:true, json: async () => path.endsWith('operation-token') ? {csrf:'fixture'} : state}; }
  });
  await new Promise(resolve => setImmediate(resolve));
  const groups = () => root.querySelectorAll('tbody[data-layer]');
  return {ids, root, groups, writes, filter(term) { ids.filter.value = term; ids.filter.listeners.input(); }};
}

test('separate columns, contiguous modules, root first, full identities and child-only layers', async () => {
  const p = await page(), [rrc, ngap, mac] = p.groups();
  assert.deepEqual(p.ids['module-suggestions'].children.map(n=>n.value),['mac','ngap.setup','rlc','rrc','rrc.ccch','rrc.fsm','rrc.fsm.timer']);
  assert.deepEqual(p.root.querySelector('thead').children[0].children.map(n => n.textContent), ['Layer','Module','Configured','Effective at source','Requested override']);
  assert.deepEqual(rrc.children.map(n => n.dataset.module), ['rrc','rrc.ccch','rrc.fsm','rrc.fsm.timer']);
  assert.equal(rrc.querySelector('.log-layer-cell').rowSpan, 4);
  assert.equal(rrc.querySelector('.log-layer-cell').scope, 'rowgroup');
  assert.equal(rrc.children[0].children[1].textContent, 'Layer policy');
  assert.equal(rrc.children[3].children[0].textContent, 'fsm.timer');
  assert.equal(rrc.children[3].children[0].title, 'rrc.fsm.timer');
  assert.equal(ngap.children.length, 1); // No invented ngap parent control.
  assert.equal(ngap.children[0].children[1].textContent, 'setup');
  assert.equal(mac.children.length, 1); // No invented native submodules.
});

test('filtering moves layer label, recalculates spans, and restores without duplicates', async () => {
  const p = await page();
  for (const term of ['FSM','rrc.fsm','fsm']) {
    p.filter(term);
    const rrc = p.groups()[0];
    assert.equal(rrc.querySelector('.log-layer-cell').rowSpan, 2);
    assert.equal(rrc.querySelector('.log-layer-cell').parent.dataset.module, 'rrc.fsm');
    assert.equal(rrc.children[0].hidden, true);
    assert.equal(p.groups()[1].hidden, true);
  }
  p.filter('absent');
  assert.ok(p.groups().every(g => g.hidden));
  p.filter('');
  assert.ok(p.groups().every(g => !g.hidden));
  assert.equal(p.root.querySelectorAll('.log-layer-cell').length, p.groups().length);
  assert.equal(p.groups()[0].querySelector('.log-layer-cell').rowSpan, 4);
});

test('grouping and filters preserve canonical override keys and parent inheritance', async () => {
  const p = await page();
  const choose = (module, value) => {
    const row = p.root.querySelectorAll('[data-module]').find(r => r.dataset.module === module);
    const select = row.querySelector('select'); select.value = value; select.listeners.change();
  };
  choose('rrc.fsm.timer', 'DEBUG');
  choose('rrc.fsm', 'WARN');
  p.filter('fsm');
  p.ids.reason.value = 'fixture'; p.ids.duration.value = '30s';
  await p.ids.temporary.listeners.click();
  assert.deepEqual(p.writes[0].engines.go.modules, {rrc:'INFO', 'rrc.fsm':'WARN'});
  assert.deepEqual(p.writes[0].engines.c.modules, {rrc:'INFO'});
  assert.equal(p.writes[0].mode, 'temporary');
});

test('set all moves every engine to one level with no overrides, then single modules can differ', async () => {
  const p = await page();
  p.ids['all-level'].value = 'DEBUG'; p.ids['set-all'].listeners.click();
  const selects = p.root.querySelectorAll('[data-module]').map(r => r.querySelector('select').value);
  assert.ok(selects.every(v => v === ''), 'every module inherits after set all');
  const row = p.root.querySelectorAll('[data-module]').find(r => r.dataset.module === 'rrc.fsm');
  const select = row.querySelector('select'); select.value = 'WARN'; select.listeners.change();
  p.ids.reason.value = 'fixture';
  await p.ids.persist.listeners.click();
  assert.deepEqual(p.writes[0].engines.go, {level:'DEBUG', modules:{'rrc.fsm':'WARN'}});
  assert.deepEqual(p.writes[0].engines.c, {level:'DEBUG', modules:{}});
  assert.equal(p.writes[0].mode, 'persist');
});
