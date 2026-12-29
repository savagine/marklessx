import './wasm_exec.js';

let engine;

async function source(input) {
  if (input) return input;
  const url = new URL('./marklessx.wasm', import.meta.url);
  if (url.protocol === 'file:') {
    const { readFile } = await import('node:fs/promises');
    return readFile(url);
  }
  return fetch(url);
}

/** Starts the engine. Called on first use; call it yourself to pass the WebAssembly file. */
export function load(input) {
  engine ??= (async () => {
    let bytes = await source(await input);
    if (typeof Response !== 'undefined' && bytes instanceof Response) {
      if (!bytes.ok) throw new Error(`marklessx.wasm: HTTP ${bytes.status}`);
      bytes = await bytes.arrayBuffer();
    }
    const go = new globalThis.Go();
    const { instance } = await WebAssembly.instantiate(bytes, go.importObject);
    await new Promise((resolve, reject) => {
      globalThis.marklessxReady = resolve;
      go.run(instance).then(() => reject(new Error('the engine stopped')), reject);
    });
    const api = globalThis.marklessx;
    delete globalThis.marklessx;
    delete globalThis.marklessxReady;
    return api;
  })().catch(e => { engine = undefined; throw e; });
  return engine;
}

const bytes = d => typeof d === 'string' ? new TextEncoder().encode(d) : d instanceof ArrayBuffer ? new Uint8Array(d) : new Uint8Array(d.buffer, d.byteOffset, d.byteLength);

async function call(op, data, name, options) {
  const api = await load();
  const r = api[op](bytes(data), name ?? (typeof data === 'string' ? 'text.txt' : ''), JSON.stringify(options ?? {}));
  if (r.error) throw new Error(r.error);
  return r;
}

/** Lists the marks in a file or string. */
export async function inspect(data, name, options) {
  return JSON.parse((await call('inspect', data, name, options)).report);
}

/** Returns a clean copy and a report of what was removed. */
export async function clean(data, name, options) {
  const r = await call('clean', data, name, options);
  return { data: r.data, report: JSON.parse(r.report) };
}

/** Cleans a string and returns a string. */
export async function cleanText(text, options) {
  return text === '' ? '' : new TextDecoder('utf-8', { ignoreBOM: true }).decode((await clean(text, 'text.txt', options)).data);
}

export const formats = async () => JSON.parse((await load()).formats());
export const rules = async () => JSON.parse((await load()).rules());
