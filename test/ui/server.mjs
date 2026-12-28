// Serves the UI from web/ with a fake API that the tests control.
import { createServer } from 'node:http';
import { readFile } from 'node:fs/promises';
import { extname } from 'node:path';

const web = new URL('../../web/', import.meta.url);
const types = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml' };

export const pod = name => ({ name, node: 'gpu-01', role: 'Replica', phase: 'Running', ready: true, gpus: ['GPU-1'] });

export function model(overrides = {}) {
  return {
    namespace: 'ml', name: 'qwen', generation: 1,
    spec: { minReplicas: 1, maxReplicas: 2, maxStandby: 0, placement: { nodeNames: ['gone-01'] }, ...overrides },
    status: { phase: 'Ready', replicas: 2, pods: [pod('pod-a'), pod('pod-b')],
      nodes: [{ name: 'gpu-01', phase: 'Ready', readiness: { source: 'Build', freeGPUs: 1 } }] },
  };
}

export async function start() {
  const api = {
    signedIn: true,
    nodes: [{ name: 'gpu-01', spec: {}, status: { gpus: [] } }],
    models: [model()],
    streamStatus: 200,
    streamsOpened: 0,
    requests: [], // changes the page sent
    patch: () => ({ status: 200 }), // answer to a change of a model
  };
  const streams = new Set();
  const snapshot = () => `event: gpunodes\ndata: ${JSON.stringify({ items: api.nodes, workloads: [], models: api.models })}\n\n`;
  api.push = () => { for (const s of streams) s.write(snapshot()); };
  api.dropStreams = () => { for (const s of streams) s.destroy(); };

  const server = createServer(async (req, res) => {
    const { pathname } = new URL(req.url, 'http://x');
    const json = (status, body) => { res.writeHead(status, { 'Content-Type': 'application/json' }); res.end(JSON.stringify(body)); };
    if (!pathname.startsWith('/api/')) {
      const name = pathname === '/' ? 'index.html' : pathname.slice(1);
      try {
        const data = await readFile(new URL(name, web));
        res.writeHead(200, { 'Content-Type': types[extname(name)] || 'application/octet-stream' });
        res.end(data);
      } catch { res.writeHead(404).end(); }
      return;
    }
    if (pathname === '/api/auth') return json(200, { token: true, oidc: true, proxy: false });
    if (!api.signedIn) return json(401, { error: 'not signed in' });
    if (req.method !== 'GET') {
      let text = '';
      for await (const chunk of req) text += chunk;
      const body = text ? JSON.parse(text) : null;
      api.requests.push({ method: req.method, path: pathname, body });
      if (req.method === 'POST') return res.writeHead(202).end();
      const answer = api.patch(body);
      return json(answer.status, answer.body || api.models[0]);
    }
    switch (pathname) {
      case '/api/session': return json(200, { user: { username: 'alice' }, access: { list: true, reserve: true, suspend: true, models: true } });
      case '/api/gpunodes': return json(200, { items: api.nodes });
      case '/api/workloads': return json(200, { items: [] });
      case '/api/models': return json(200, { items: api.models });
      case '/api/gpunodes/events':
        if (api.streamStatus !== 200) return json(api.streamStatus, { error: 'no backend' });
        api.streamsOpened++;
        res.writeHead(200, { 'Content-Type': 'text/event-stream' });
        streams.add(res);
        res.on('close', () => streams.delete(res));
        res.write(snapshot());
        return;
      default: return json(404, { error: 'unknown' });
    }
  });
  await new Promise(r => server.listen(0, '127.0.0.1', r));
  api.url = `http://127.0.0.1:${server.address().port}`;
  api.close = () => { server.closeAllConnections(); return new Promise(r => server.close(r)); };
  return api;
}
