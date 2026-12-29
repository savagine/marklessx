// Talks to the engine: the local server when there is one, WebAssembly otherwise.
// askToken(wrong) resolves to an access token typed by the visitor.
export async function connect(askToken) {
  let health;
  try {
    const r = await fetch('api/v1/health');
    if (r.ok && r.headers.get('content-type')?.includes('json')) health = await r.json();
  } catch { /* static hosting */ }
  return health?.status === 'ok' ? server(health, askToken) : local();
}

function server(health, askToken) {
  let token = '';
  try { token = sessionStorage.getItem('token') || ''; } catch { /* private mode */ }
  let asking;
  const login = wrong => asking ??= askToken(wrong).then(t => {
    token = t; asking = undefined;
    try { sessionStorage.setItem('token', t); } catch { /* private mode */ }
  });
  return {
    kind: 'server',
    info: async () => ({ version: health.version, rules: await (await fetch('api/v1/rules')).json() }),
    clean: async (blob, name, options) => {
      const q = new URLSearchParams({ name });
      for (const [k, v] of Object.entries(options)) if (v && String(v)) q.set(k, v);
      for (;;) {
        if (health.auth && !token) await login(false);
        const used = token;
        const r = await fetch(`api/v1/clean?${q}`, { method: 'POST', body: blob, headers: { Accept: 'multipart/form-data', ...(token && { Authorization: 'Bearer ' + token }) } });
        if (r.status === 401) {
          if (token === used) { token = ''; await login(true); }
          continue;
        }
        if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || `HTTP ${r.status}`);
        const form = await r.formData();
        return { report: JSON.parse(form.get('report')), data: form.get('file') };
      }
    },
  };
}

function local() {
  const w = new Worker('worker.js'), wait = new Map();
  let id = 0;
  w.onmessage = ({ data }) => { const p = wait.get(data.id); wait.delete(data.id); data.error ? p.reject(new Error(data.error)) : p.resolve(data.value); };
  w.onerror = e => { for (const p of wait.values()) p.reject(new Error(e.message || 'engine error')); wait.clear(); };
  const ask = m => new Promise((resolve, reject) => { wait.set(++id, { resolve, reject }); w.postMessage({ ...m, id }, m.bytes ? [m.bytes.buffer] : []); });
  return {
    kind: 'local',
    info: () => ask({ op: 'info' }),
    clean: async (blob, name, options) => {
      const r = await ask({ op: 'clean', bytes: new Uint8Array(await blob.arrayBuffer()), name, options });
      return { report: r.report, data: new Blob([r.data]) };
    },
  };
}
