const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

const html = fs.readFileSync(__dirname + '/index.html', 'utf8');
const script = [...html.matchAll(/<script(?:\s[^>]*)?>([\s\S]*?)<\/script>/g)].map(x => x[1]).find(x => x.includes('const viewerOnly'));

// Minimal DOM doubles exercise the shipped page script without an SDK, CDN,
// browser installation, or a second TUI. PNG byte/dimension checks run in Go.
function page(viewerOnly = false) {
  class Element {
    constructor(tag = 'div') {
      this.tag = tag; this.children = []; this.style = {}; this.dataset = {}; this.attributes = {};
      this.events = {}; this.hidden = false; this.textContent = ''; this.className = '';
      this.classList = {
        contains: name => this.className.split(' ').includes(name),
        toggle: (name, enabled) => {
          const names = new Set(this.className.split(' ').filter(Boolean));
          if (enabled) names.add(name); else names.delete(name);
          this.className = [...names].join(' ');
        },
      };
    }
    append(...items) { for (const item of items) { item.parent = this; this.children.push(item); } }
    replaceChildren(...items) { this.children = []; this.append(...items); }
    remove() { this.parent.children = this.parent.children.filter(x => x !== this); }
    setAttribute(name, value) { this.attributes[name] = value; }
    removeAttribute(name) { delete this.attributes[name]; if (name === 'src') this.src = ''; }
    addEventListener(name, handler) { (this.events[name] ||= []).push(handler); }
    closest() { return this.tag === 'button' || this.tag === 'a' ? this : null; }
    fire(name, event = {}) { for (const handler of this.events[name] || []) handler(event); }
  }
  const nodes = new Map();
  const document = new Element('document'); document.body = new Element('body'); document.body.clientWidth = 1500;
  document.getElementById = id => {
    if (!nodes.has(id)) nodes.set(id, new Element(['big-fonts', 'render-sizes', 'back-to-tui'].includes(id) ? 'button' : 'div'));
    return nodes.get(id);
  };
  document.createElement = tag => new Element(tag);
  const window = new Element('window'); window.dispatchEvent = event => window.fire(event.type, event);
  const loads = [], sockets = [], sources = [];
  class Image { set src(value) { this.url = value; loads.push(this); } }
  class WebSocket {
    static OPEN = 1;
    constructor() { this.readyState = 1; this.sent = []; sockets.push(this); }
    send(data) { this.sent.push(data); }
  }
  class EventSource { constructor() { sources.push(this); } }
  class Terminal {
    constructor() { this.cols = 100; this.rows = 40; }
    loadAddon() {} open() {} focus() {} blur() {} write() {} onData() {}
  }
  const context = { document, window, Image, WebSocket, EventSource, Terminal,
    FitAddon: { FitAddon: class { fit() {} } }, ResizeObserver: class { observe() {} },
    location: { protocol: 'http:', host: 'localhost' }, TextEncoder, Uint8Array,
    requestAnimationFrame: fn => fn(), Event: class { constructor(type) { this.type = type; } },
  };
  vm.runInNewContext(script.replace('const viewerOnly = false;', 'const viewerOnly = ' + viewerOnly + ';'), context);
  if (sockets[0]) sockets[0].onopen();
  return { document, nodes, loads, sockets, state: value => sources[0].onmessage({ data: JSON.stringify(value) }) };
}

function collection(overrides = {}) {
  return { view: 'screens', collectionId: 'normal', fontScale: 1, fqn: 'Example · screen sizes',
    previews: ['compact', 'phone', 'tablet'].map((id, i) => ({ id, label: id, widthDp: [360, 412, 840][i], heightDp: [800, 915, 1180][i], src: '/images/' + id + '.png', hasScreenshot: true })), ...overrides };
}

test('screen mode uses original images across the whole page, without the old sidebar', () => {
  const p = page(); p.state(collection());
  assert(p.document.body.classList.contains('screens-view'));
  assert.match(html, /body\.screens-view #terminal-pane, body\.screens-view #divider \{ display: none; \}/);
  assert.match(html, /body\.screens-view #preview-pane \{ width: 100% !important;/);
  assert.match(html, /body\.screens-view #preview-image-container \{ display: none; \}/);
  const grid = p.nodes.get('screen-grid'); assert.equal(grid.children.length, 3);
  for (const load of p.loads) load.onload();
  for (const [i, card] of grid.children.entries()) {
    const original = collection().previews[i].src;
    assert.equal(card.children[2].children[0].src, original);
    assert.equal(card.children[2].children[0].hidden, false);
    assert.equal(card.children[0].children[2].href, original);
  }
  assert.equal(p.nodes.get('preview-image').style.display, 'none');
  p.nodes.get('big-fonts').fire('click'); p.nodes.get('render-sizes').fire('click'); p.nodes.get('back-to-tui').fire('click');
  assert.deepEqual(p.sockets[0].sent.slice(-3), ['b', 'r', '\x1b']);
  p.document.fire('keydown', { key: 'b', target: grid, preventDefault() {} });
  assert.equal(p.sockets[0].sent.at(-1), 'b');
});

test('dirty metadata survives loads and stale responses cannot overwrite newer pixels', () => {
  const p = page(); p.state(collection());
  const old = p.loads[0];
  p.state(collection({ dirty: true, capturing: true, previews: collection().previews.map(x => ({ ...x, dirty: true })) }));
  old.onload();
  const card = p.nodes.get('screen-grid').children[0];
  assert.match(card.children[1].textContent, /dirty.*rendering/);
  assert.match(card.children[1].className, /dirty/);
  const next = collection(); next.previews[0].src = '/images/new.png'; p.state(next); const stale = p.loads.at(-1);
  const newest = collection(); newest.previews[0].src = '/images/newest.png'; p.state(newest); const latest = p.loads.at(-1);
  latest.onload(); stale.onload();
  assert.equal(card.children[2].children[0].src, '/images/newest.png');
  p.state(collection({ collectionId: 'big', fontScale: 2, capturing: true, previews: collection().previews.map(x => ({ ...x, src: '', hasScreenshot: false })) }));
  old.onload();
  for (const card of p.nodes.get('screen-grid').children) assert.equal(card.children[2].children[0].hidden, true);
  assert.equal(p.nodes.get('big-fonts').attributes['aria-pressed'], 'true');
});

test('closing the collection restores the single viewer and attached viewers do not spawn a TUI', () => {
  const p = page(); p.state(collection());
  p.state({ view: 'preview', fqn: 'example.Screen', hasScreenshot: true, timestamp: 42 });
  assert.equal(p.document.body.classList.contains('screens-view'), false);
  assert.equal(p.nodes.get('screen-grid').children.length, 0);
  assert.equal(p.nodes.get('preview-image').src, '/screenshot?t=42');
  const attached = page(true); attached.state(collection());
  assert.equal(attached.sockets.length, 0);
  assert(attached.document.body.classList.contains('viewer-only'));
});
