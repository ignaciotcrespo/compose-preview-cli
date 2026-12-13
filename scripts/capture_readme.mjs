#!/usr/bin/env node
// Capture the shipped web page, its real PTY/TUI and real Android-rendered PNGs.
// Requires Node 22+, Go, Android CLI, the sample's Android SDK/JDK and Chrome.
// No browser automation libraries, mocked renderer, emulator or IDE are used.
import { spawn, execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdtemp, mkdir, readFile, writeFile, rm } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const project = path.join(root, 'examples/daylight');
const output = path.resolve(process.argv[2] || path.join(root, 'docs/screenshots'));
const chrome = process.env.CHROME_BIN || [
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/usr/bin/google-chrome', '/usr/bin/chromium', '/usr/bin/chromium-browser',
].find(existsSync);
if (!chrome) throw new Error('Set CHROME_BIN to a Chrome/Chromium executable.');
const work = await mkdtemp(path.join(tmpdir(), 'compose-preview-readme-'));
const binary = path.join(work, process.platform === 'win32' ? 'compose-preview.exe' : 'compose-preview');
const launcher = path.join(work, process.platform === 'win32' ? 'serve-readme.exe' : 'serve-readme');
const environment = { ...process.env, COMPOSE_PREVIEW_CACHE_DIR: path.join(work, 'cache') };
// The captured browser terminal supports color. Do not inherit an automation
// runner's NO_COLOR/TERM=dumb settings into this isolated interactive session.
delete environment.NO_COLOR;
environment.TERM = 'xterm-256color';
environment.COLORTERM = 'truecolor';
let browser, server, cdp;
let complete = false;
const delay = ms => new Promise(resolve => setTimeout(resolve, ms));
const sha = bytes => createHash('sha256').update(bytes).digest('hex');
const files = [];

async function until(fn, description, timeout = 180_000) {
  const deadline = Date.now() + timeout;
  while (Date.now() < deadline) {
    const value = await fn();
    if (value) return value;
    await delay(150);
  }
  throw new Error('Timed out waiting for ' + description);
}

class CDP {
  constructor(socket) {
    this.socket = socket; this.next = 0; this.pending = new Map();
    socket.addEventListener('message', event => {
      const message = JSON.parse(event.data);
      const promise = this.pending.get(message.id);
      if (!promise) return;
      this.pending.delete(message.id);
      clearTimeout(promise.timer);
      if (message.error) promise.reject(new Error(JSON.stringify(message.error)));
      else promise.resolve(message.result);
    });
  }
  static async connect(url) {
    const socket = new WebSocket(url);
    await new Promise((resolve, reject) => {
      socket.addEventListener('open', resolve, { once: true });
      socket.addEventListener('error', reject, { once: true });
    });
    return new CDP(socket);
  }
  send(method, params = {}) {
    return new Promise((resolve, reject) => {
      const id = ++this.next;
      const timer = setTimeout(() => { this.pending.delete(id); reject(new Error('CDP timeout: ' + method)); }, 30_000);
      this.pending.set(id, { resolve, reject, timer });
      this.socket.send(JSON.stringify({ id, method, params }));
    });
  }
  close() { this.socket.close(); }
}

async function evaluate(expression) {
  const response = await cdp.send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true });
  if (response.exceptionDetails) throw new Error(JSON.stringify(response.exceptionDetails));
  return response.result.value;
}
async function key(key, code, number, text) {
  await cdp.send('Input.dispatchKeyEvent', { type: 'keyDown', key, code, windowsVirtualKeyCode: number, ...(text ? { text } : {}) });
  await cdp.send('Input.dispatchKeyEvent', { type: 'keyUp', key, code, windowsVirtualKeyCode: number });
  // Let the PTY distinguish a standalone Escape from an Alt-key sequence.
  // Chrome acknowledging input does not mean Bubble Tea has consumed it yet.
  await delay(100);
}
async function screenshot(filename, description) {
  await evaluate('document.fonts.ready');
  await evaluate('new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))');
  const { data } = await cdp.send('Page.captureScreenshot', { format: 'png', captureBeyondViewport: false });
  const bytes = Buffer.from(data, 'base64');
  await writeFile(path.join(output, filename), bytes);
  files.push({ file: filename, description, sha256: sha(bytes), width: 1600, height: 1050 });
  console.log('Captured ' + filename);
}
async function screenReady(scale) {
  return evaluate(`(() => {
    const state = window.__readmeState;
    const images = [...document.querySelectorAll('.screen-card-image img')];
    return state?.view === 'screens' && state.fontScale === ${scale} && !state.capturing && !state.error &&
      state.previews.length === 3 && state.previews.every(p => p.hasScreenshot && !p.dirty) &&
      images.length === 3 && images.every(i => !i.hidden && i.complete && i.naturalWidth > 0);
  })()`);
}

try {
  await mkdir(output, { recursive: true });
  console.log('Building CLI and screenshot server…');
  execFileSync('go', ['build', '-o', binary, './cmd/compose-preview'], { cwd: root, env: environment, stdio: 'inherit' });
  execFileSync('go', ['build', '-o', launcher, 'scripts/serve_readme.go'], { cwd: root, env: environment, stdio: 'inherit' });
  server = spawn(launcher, ['-binary', binary, '-project', project, '-work', work], { cwd: root, env: environment, stdio: ['ignore', 'pipe', 'inherit'] });
  const url = await new Promise((resolve, reject) => {
    let text = '';
    const timer = setTimeout(() => reject(new Error('Screenshot server did not start')), 30_000);
    server.stdout.on('data', chunk => {
      text += chunk;
      if (text.includes('\n')) { clearTimeout(timer); resolve(JSON.parse(text.split('\n')[0]).url); }
    });
    server.once('error', error => { clearTimeout(timer); reject(error); });
    server.once('exit', code => { clearTimeout(timer); reject(new Error('Screenshot server exited: ' + code)); });
  });
  browser = spawn(chrome, ['--headless=new', '--no-first-run', '--no-default-browser-check',
    '--remote-debugging-address=127.0.0.1', '--remote-debugging-port=0',
    '--user-data-dir=' + path.join(work, 'chrome'), 'about:blank'], { stdio: ['ignore', 'ignore', 'pipe'] });
  let browserLog = '';
  browser.stderr.on('data', bytes => { browserLog += bytes; });
  const port = await until(async () => {
    if (browser.exitCode !== null) throw new Error('Chrome exited: ' + browserLog);
    try { return (await readFile(path.join(work, 'chrome/DevToolsActivePort'), 'utf8')).split('\n')[0]; }
    catch { return false; }
  }, 'Chrome debugging endpoint', 30_000);
  const targets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  cdp = await CDP.connect(targets.find(target => target.type === 'page').webSocketDebuggerUrl);
  await cdp.send('Page.enable');
  await cdp.send('Emulation.setDeviceMetricsOverride', { width: 1600, height: 1050, deviceScaleFactor: 1, mobile: false });
  await cdp.send('Page.navigate', { url });
  await until(() => evaluate(`document.querySelector('.xterm-rows')?.textContent.includes('DaylightPreview')`), 'compiled sample discovery');
  await evaluate(`window.__readmeEvents = new EventSource('/events'); window.__readmeEvents.onmessage = e => { window.__readmeState = JSON.parse(e.data); }; document.querySelector('.xterm-helper-textarea').focus();`);
  // Real keyboard events drive the existing search and render controls.
  await cdp.send('Input.insertText', { text: '/' });
  await cdp.send('Input.insertText', { text: 'DaylightPreview' });
  await key('Enter', 'Enter', 13, '\r'); // confirm search
  await key('Enter', 'Enter', 13, '\r'); // render
  await until(() => evaluate(`window.__readmeState?.hasScreenshot && !window.__readmeState?.capturing && !window.__readmeState?.error && document.querySelector('#preview-image').complete && document.querySelector('#preview-image').naturalWidth > 0`), 'fresh single preview');
  // Show the complete sample catalog in the overview, with the cached light
  // preview selected. This uses only the normal filter/navigation controls.
  await cdp.send('Input.insertText', { text: '/' });
  await key('Escape', 'Escape', 27);
  await until(() => evaluate(`document.querySelector('.xterm-rows')?.textContent.includes('DaylightDarkPreview')`), 'cleared filter');
  await cdp.send('Input.insertText', { text: '2' });
  await key('ArrowDown', 'ArrowDown', 40);
  await until(() => evaluate(`window.__readmeState?.fqn?.includes('DaylightPreview') && window.__readmeState.hasScreenshot && document.querySelector('.xterm-rows')?.textContent.includes('DaylightDarkPreview') && document.querySelector('#preview-image').complete && document.querySelector('#preview-image').naturalWidth > 0`), 'full catalog with light preview selected');
  await screenshot('web-viewer.png', 'Real web viewer with the PTY-backed TUI and original Compose preview.');
  const original = Buffer.from(await (await fetch(url + '/screenshot')).arrayBuffer());
  await writeFile(path.join(output, 'daylight.png'), original);
  files.push({ file: 'daylight.png', description: 'Original PNG produced by the Android renderer; no device frame or image editing.', sha256: sha(original), width: original.readUInt32BE(16), height: original.readUInt32BE(20) });
  await cdp.send('Input.insertText', { text: 's' });
  await until(() => screenReady(1), 'three fresh screen-size previews');
  await screenshot('screen-sizes.png', 'Real web screen-size view: Compact, Phone and Tablet at 100% fonts.');
  await evaluate(`document.querySelector('#big-fonts').click()`);
  await until(() => screenReady(2), 'three fresh 200% font previews');
  await screenshot('big-fonts.png', 'The same live web view after toggling 200% fonts.');
  await evaluate(`document.querySelector('#back-to-tui').click()`);
  await until(() => evaluate(`!document.body.classList.contains('screens-view') && !document.querySelector('#preview-image').hidden`), 'return to the TUI');
  const browserVersion = execFileSync(chrome, ['--version'], { encoding: 'utf8' }).trim();
  const androidVersion = execFileSync('android', ['--version'], { encoding: 'utf8' }).trim();
  const source = await readFile(path.join(project, 'app/src/main/java/dev/composepreview/daylight/DaylightScreen.kt'));
  const manifest = { capturedAt: new Date().toISOString(), command: 'node scripts/capture_readme.mjs',
    sample: 'examples/daylight', sourceSha256: sha(source),
    capture: 'Chrome DevTools Protocol, unmodified viewport screenshots of the shipped page; real PTY and Android renderer',
    platform: `${process.platform}/${process.arch}`, browserVersion, androidVersion,
    renderer: 'auto', graphics: 'none (browser displays original PNGs)', files };
  await writeFile(path.join(output, 'capture.json'), JSON.stringify(manifest, null, 2) + '\n');
  complete = true;
} catch (error) {
  if (cdp) {
    try { const { data } = await cdp.send('Page.captureScreenshot'); await writeFile(path.join(work, 'failure.png'), Buffer.from(data, 'base64')); } catch {}
  }
  console.error('Capture artifacts retained at ' + work);
  throw error;
} finally {
  cdp?.close();
  const children = [browser, server].filter(Boolean);
  for (const child of children) child.kill('SIGTERM');
  await Promise.all(children.map(child => new Promise(resolve => {
    if (child.exitCode !== null || child.signalCode !== null) return resolve();
    const timer = setTimeout(() => { child.kill('SIGKILL'); resolve(); }, 10_000);
    child.once('exit', () => { clearTimeout(timer); resolve(); });
  })));
  // Keep artifacts on failure for diagnosis; successful sessions are isolated
  // and disposable, including the Chrome profile and renderer cache.
  if (complete) await rm(work, { recursive: true, force: true });
}
