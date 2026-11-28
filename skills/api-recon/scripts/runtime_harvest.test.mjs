import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync } from 'node:fs';
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import test from 'node:test';

const script = fileURLToPath(new URL('./runtime_harvest.js', import.meta.url));
const chromium = process.env.CHROMIUM || [
  'C:/Program Files/Google/Chrome/Application/chrome.exe',
  'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe',
  '/usr/bin/chromium',
  '/usr/bin/google-chrome',
].find(existsSync);

test('runtime harvest captures authenticated routes, responses, stubs, WS and SSE', { timeout: 45000 }, async t => {
  assert.ok(chromium, 'Set CHROMIUM to an existing Chromium/Chrome/Edge executable');
  const temp = await mkdtemp(path.join(os.tmpdir(), 'artex-recon-'));
  t.after(() => rm(temp, { recursive: true, force: true }));
  const sockets = new Set();
  const server = http.createServer(async (req, res) => {
    if (req.url.startsWith('/api/')) {
      let body = '';
      for await (const chunk of req) body += chunk;
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ code: 401, cookie: req.headers.cookie, body }));
      return;
    }
    res.writeHead(200, { 'Content-Type': 'text/html' });
    res.end(`<!doctype html><a href="/linked">Link</a><script>
      fetch('/api/probe', { method: 'POST', body: JSON.stringify({ token: localStorage.getItem('token') }) })
        .then(r => r.json()).then(r => { if (r.code === 0) fetch('/api/unlocked'); });
      fetch('/api/menu').then(r => r.json()).then(r => { if (r.ready) fetch('/api/stub-unlocked'); });
      new EventSource('/api/events');
      const ws = new WebSocket('ws://' + location.host + '/socket');
      ws.onopen = () => ws.send('fixture-request');
    </script>`);
  });
  server.on('connection', socket => {
    sockets.add(socket);
    socket.on('close', () => sockets.delete(socket));
  });
  server.on('upgrade', (req, socket) => {
    const accept = createHash('sha1').update(req.headers['sec-websocket-key'] + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest('base64');
    socket.write(`HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ${accept}\r\n\r\n`);
    socket.write(Buffer.concat([Buffer.from([0x81, 16]), Buffer.from('fixture-response')]));
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  t.after(async () => {
    for (const socket of sockets) socket.destroy();
    await new Promise(resolve => server.close(resolve));
  });
  const configPath = path.join(temp, 'config.json');
  await writeFile(configPath, JSON.stringify({
    baseUrl: `http://127.0.0.1:${server.address().port}/`,
    chromium,
    cookies: [{ name: 'auth', value: 'fixture-session' }],
    localStorage: { token: 'fixture-token' },
    routes: ['/detail'],
    waitMs: 400,
    perRouteMs: 400,
    stubs: [{ match: '/api/menu$', body: { ready: true } }],
  }));
  await writeFile(path.join(temp, 'api_static.txt'), '/api/static-only\n');
  const env = { ...process.env };
  for (const key of Object.keys(env)) {
    if (/^(http|https|all)_proxy$/i.test(key)) delete env[key];
  }
  const child = spawn(process.execPath, [script, configPath], { env, windowsHide: true });
  t.after(() => { if (child.exitCode === null) child.kill(); });
  let output = '';
  child.stdout.on('data', chunk => { output += chunk; });
  child.stderr.on('data', chunk => { output += chunk; });
  const code = await new Promise((resolve, reject) => {
    const timer = setTimeout(() => { child.kill(); reject(new Error(`Harvest timed out\n${output}`)); }, 30000);
    child.once('error', err => { clearTimeout(timer); reject(err); });
    child.once('close', code => { clearTimeout(timer); resolve(code); });
  });
  if (process.env.ARTEX_HARVEST_DIAGNOSTICS === '1') t.diagnostic(output);
  assert.equal(code, 0, output);
  const result = JSON.parse(await readFile(path.join(temp, 'runtime_api.json'), 'utf8'));
  assert.deepEqual(result.shell.links, ['/linked']);
  assert.equal(result.shell.loginForm, false);
  for (const route of ['/detail', '/linked']) {
    assert.ok(result.perRoute[route].includes('POST /api/probe'), `Missing route capture: ${route}`);
  }
  const probe = result.rec.find(r => r.u === '/api/probe');
  assert.equal(JSON.parse(probe.b).token, 'fixture-token');
  assert.equal(JSON.parse(probe.resp).cookie, 'auth=fixture-session');
  assert.ok(result.uniq.includes('GET /api/unlocked'), 'Forwarded responses must be neutralized');
  assert.ok(result.uniq.includes('GET /api/stub-unlocked'), 'Menu stubs must unblock the page');
  assert.deepEqual(result.sse, ['/api/events']);
  assert.ok(result.wsEndpoints.some(url => url.endsWith('/socket')));
  assert.ok(result.ws.some(frame => frame.dir === 'recv' && frame.data === 'fixture-response'));
  assert.ok(result.ws.some(frame => frame.dir === 'send' && frame.data === 'fixture-request'));
  const merged = (await readFile(path.join(temp, 'api_merged.txt'), 'utf8')).split('\n');
  assert.ok(merged.includes('/api/static-only'));
  assert.ok(merged.includes('/api/probe'));
});
