// Runs the WebAssembly engine off the main thread.
importScripts('wasm_exec.js');
const ready = new Promise((resolve, reject) => {
  self.marklessxReady = resolve;
  const go = new Go();
  fetch('marklessx.wasm')
    .then(r => { if (!r.ok) throw new Error('engine not found'); return r.arrayBuffer(); })
    .then(b => WebAssembly.instantiate(b, go.importObject))
    .then(r => go.run(r.instance))
    .then(() => reject(new Error('the engine stopped')), reject);
});
onmessage = async ({ data: { id, op, bytes, name, options } }) => {
  try {
    await ready;
    if (op === 'info') {
      postMessage({ id, value: { version: marklessx.version, rules: JSON.parse(marklessx.rules()) } });
      return;
    }
    const r = marklessx[op](bytes, name, JSON.stringify(options || {}));
    if (r.error) throw new Error(r.error);
    postMessage({ id, value: { report: JSON.parse(r.report), data: r.data } }, r.data ? [r.data.buffer] : []);
  } catch (e) {
    postMessage({ id, error: String(e.message || e) });
  }
};
