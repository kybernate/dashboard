// A headless Chrome driven through the DevTools protocol, without packages.
import { spawn } from 'node:child_process';
import { existsSync, mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { once } from 'node:events';

const candidates = [
  process.env.CHROME,
  '/usr/bin/google-chrome',
  '/usr/bin/chromium',
  '/usr/bin/chromium-browser',
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
];

export const chromePath = candidates.find(p => p && existsSync(p));

export const sleep = ms => new Promise(r => setTimeout(r, ms));

export async function launch() {
  const profile = mkdtempSync(join(tmpdir(), 'dashboard-ui-'));
  const args = ['--headless=new', '--remote-debugging-port=0', `--user-data-dir=${profile}`, '--no-first-run',
    '--no-default-browser-check', '--disable-background-networking', '--disable-component-update', '--disable-sync',
    // The page may reach nothing but the test server.
    '--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE 127.0.0.1'];
  // The runners of the CI allow no user namespaces for the sandbox.
  if (process.env.CI) args.push('--no-sandbox', '--disable-dev-shm-usage');
  const chrome = spawn(chromePath, [...args, 'about:blank'], { stdio: ['ignore', 'ignore', 'pipe'] });
  const port = await new Promise((resolve, reject) => {
    let log = '';
    const timer = setTimeout(() => reject(new Error(`Chrome did not start: ${log}`)), 90000);
    chrome.stderr.on('data', d => {
      log += d;
      const m = log.match(/ws:\/\/127\.0\.0\.1:(\d+)\//);
      if (m) { clearTimeout(timer); resolve(m[1]); }
    });
    chrome.on('exit', code => reject(new Error(`Chrome ended with ${code}: ${log}`)));
  });
  let target;
  for (let i = 0; !target && i < 100; i++) {
    target = (await (await fetch(`http://127.0.0.1:${port}/json`)).json()).find(x => x.type === 'page');
    if (!target) await sleep(100);
  }
  const ws = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => { ws.onopen = resolve; ws.onerror = reject; });
  let id = 0;
  const waiting = new Map();
  ws.onmessage = e => {
    const m = JSON.parse(e.data);
    if (!m.id) return;
    const { resolve, reject } = waiting.get(m.id);
    waiting.delete(m.id);
    if (m.error) reject(new Error(m.error.message)); else resolve(m.result);
  };
  const send = (method, params = {}) => new Promise((resolve, reject) => {
    waiting.set(++id, { resolve, reject });
    ws.send(JSON.stringify({ id, method, params }));
  });
  const run = async expression => {
    const r = await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error(`${expression}: ${r.exceptionDetails.exception?.description || r.exceptionDetails.text}`);
    return r.result.value;
  };
  await send('Emulation.setFocusEmulationEnabled', { enabled: true });
  // The tests read the English texts.
  await send('Page.enable');
  await send('Page.addScriptToEvaluateOnNewDocument', { source: `try { localStorage.setItem('kybernate-lang', 'en'); } catch { /* about:blank */ }` });
  return {
    run,
    goto: url => send('Page.navigate', { url }),
    // Waits until the expression is true in the page.
    async until(expression, timeout = 30000) {
      const end = Date.now() + timeout;
      for (;;) {
        // Between two pages there is no document to ask.
        if (await run(expression).catch(() => false)) return;
        if (Date.now() > end) throw new Error(`timed out waiting for: ${expression}`);
        await sleep(50);
      }
    },
    // A real click: mouse events at the position of the element.
    async click(selector) {
      const { x, y } = await run(`(() => { const el = document.querySelector(${JSON.stringify(selector)}); el.scrollIntoView({ block: 'center' }); const r = el.getBoundingClientRect(); return { x: r.x + r.width / 2, y: r.y + r.height / 2 }; })()`);
      for (const type of ['mousePressed', 'mouseReleased']) await send('Input.dispatchMouseEvent', { type, x, y, button: 'left', clickCount: 1 });
    },
    async enter() {
      const key = { key: 'Enter', code: 'Enter', windowsVirtualKeyCode: 13 };
      await send('Input.dispatchKeyEvent', { type: 'keyDown', text: '\r', ...key });
      await send('Input.dispatchKeyEvent', { type: 'keyUp', ...key });
    },
    async close() {
      ws.close();
      if (chrome.exitCode === null) {
        const gone = once(chrome, 'exit');
        chrome.kill();
        await gone;
      }
      rmSync(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
    },
  };
}
