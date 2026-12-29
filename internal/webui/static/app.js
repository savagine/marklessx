import { connect } from './engine.js';
import { T, translate } from './i18n.js';
import { icon, landing, still } from './landing.js';
import { save } from './save.js';
import { zip } from './zip.js';

const $ = id => document.getElementById(id);
const store = { get: k => { try { return localStorage.getItem(k); } catch { return null; } }, set: (k, v) => { try { localStorage.setItem(k, v); } catch { /* private mode */ } } };
let lang = store.get('lang') || (navigator.language.startsWith('es') ? 'es' : 'en');
let rules = {}, items = [];
const t = k => T[lang][k];
const el = (tag, cls, ...kids) => { const e = document.createElement(tag); if (cls) e.className = cls; e.append(...kids.filter(k => k !== undefined && k !== '')); return e; };
const button = (cls, glyph, text, fn) => { const b = el('button', cls, icon(glyph), el('span', '', text)); b.type = 'button'; b.onclick = fn; return b; };
const size = n => n >= 1048576 ? (n / 1048576).toFixed(1) + ' MB' : n >= 1024 ? (n / 1024).toFixed(1) + ' KB' : n + ' B';

const engine = connect(wrong => new Promise(resolve => {
  const d = $('auth');
  $('token').value = ''; $('authbad').hidden = !wrong;
  d.oncancel = e => e.preventDefault();
  d.onclose = () => $('token').value ? resolve($('token').value.trim()) : d.showModal();
  d.showModal();
}));

const flags = ['strict', 'tags', 'c2pa', 'deep', 'disclose', 'rename'];
const on = f => !!$('opt-' + f)?.checked;
const options = () => ({ deep: on('deep'), strict: on('strict'), keep: ['c2pa', 'tags'].filter(on), disclose: on('disclose') ? 'ai' : '' });

// Findings are shown by what they mean to a person: a group name and a symbol.
const groups = [[/^privacy\.location/, 'gLocation', 'pin'], [/^privacy\.(serial|device)/, 'gDevice', 'chip'], [/^privacy\.author/, 'gPerson', 'user'], [/^c2pa/, 'gC2PA', 'seal'], [/^ai\./, 'gAI', 'spark'], [/^text\./, 'gText', 'eye'], [/^pixel\./, 'gPixel', 'wave'], [/^privacy\.date/, 'gDate', 'tag'], [/^privacy/, 'gHistory', 'pages'], [/./, 'gOther', 'tag']];
const group = f => groups.find(([re]) => re.test(f.rule));
const rank = { high: 0, medium: 1, low: 2, info: 3 };
const removed = f => f.action === 'remove' || f.action === 'rewrite';

function findings(ul, list) {
  ul.replaceChildren(...[...list].sort((a, b) => rank[a.severity] - rank[b.severity]).map(f => {
    const d = [f.line && `${t('line')} ${f.line}:${f.column}`, f.where, f.detail, f.count > 1 && '×' + f.count].filter(Boolean).join(' · ');
    const fate = f.action === 'keep' ? ['kept', t('kept')] : f.action === 'detect' ? ['stays', t('stays')] : ['', t('gone')];
    const li = el('li', f.severity, el('span', 'ico', icon(group(f)[2])), el('span', '', rules[f.rule]?.[lang] || f.rule), el('span', 'fate ' + fate[0], fate[1]), d ? el('small', '', d) : '');
    li.title = t(f.severity);
    return li;
  }));
}

function cleanName(it) {
  const n = it.file.name, i = n.lastIndexOf('.'), ext = i > 0 ? n.slice(i) : '';
  if (on('rename')) return (it.neutral ??= 'file-' + [...crypto.getRandomValues(new Uint8Array(6))].map(b => b.toString(16).padStart(2, '0')).join('')) + ext.toLowerCase();
  return it.report.changed ? (i > 0 ? n.slice(0, i) : n) + '.clean' + ext : n;
}
// Browsers only offer the clipboard API over HTTPS or on localhost.
async function copy(value) {
  const done = navigator.clipboard && await navigator.clipboard.writeText(value).then(() => true, () => false);
  if (!done) { const a = el('textarea'); a.value = value; document.body.append(a); a.select(); document.execCommand('copy'); a.remove(); }
}
async function copyFrom(b, value) {
  await copy(value);
  const label = b.querySelector('span'), old = label.textContent;
  label.textContent = t('copied'); setTimeout(() => { label.textContent = old; }, 1500);
}

function state(r) {
  if (r.residual?.length) return ['warn', t('partial')];
  if (r.incomplete) return ['warn', t(r.changed ? 'unread' : 'unreadNone')];
  if (!r.changed) return ['ok', t(r.findings.length ? 'noneInfo' : 'none')];
  return ['ok', t('verified')];
}
const badge = ([cls, text]) => el('span', 'state ' + cls, icon(cls === 'ok' ? 'check' : cls === 'bad' ? 'x' : 'warn'), text);

function provenance(r) {
  const m = r.c2pa?.[0]?.at(-1);
  if (!m) return '';
  const v = m.validation, mark = (k, x) => badge([x === 'valid' ? 'ok' : x === 'invalid' ? 'bad' : 'warn', t(k)]);
  return el('div', 'proof', el('span', 'tile', icon('seal')), el('div', '', t('signed') + ' ', el('b', '', v.signer || '?'), m.claim_generator ? ` · ${m.claim_generator}` : ''),
    el('div', 'checks3', mark('cSig', v.signature), mark('cAss', v.assertions), mark('cFile', v.content)), el('p', '', t('trust')));
}

const shown = /^image\/(png|jpeg|webp|gif|avif|bmp|svg\+xml)$/;
const kinds = [[/^image/, 'image'], [/^video/, 'film'], [/^audio/, 'wave'], [/^text/, 'text'], [/./, 'pages']];
function draw(it) {
  const r = it.report, open = it.li.querySelector('details')?.open ?? items.length === 1;
  if (it.url) URL.revokeObjectURL(it.url);
  it.url = '';
  const type = r?.mime || it.file.type || 'application/x', glyph = kinds.find(([re]) => re.test(type))[1];
  const pic = el('div', 'pic', el('div', 'kind', icon(glyph), (r?.format || it.file.name.split('.').pop()).slice(0, 8)));
  const source = r && shown.test(r.mime) ? new Blob([it.data], { type: r.mime }) : !r && shown.test(it.file.type) ? it.file : null;
  if (source) { it.url = URL.createObjectURL(source); const img = el('img'); img.alt = ''; img.src = it.url; img.onerror = () => img.remove(); pic.append(img); }
  const body = el('div', '', el('div', 'name', it.file.name)), row = el('div', 'file', pic, body);
  it.li.className = r || it.error ? '' : 'busy';
  it.li.replaceChildren(row);
  if (it.error) { body.append(el('div', 'meta', size(it.file.size)), badge(['bad', translate(it.error, lang)])); return; }
  if (!r) { body.append(el('div', 'meta', size(it.file.size)), el('span', 'state', t('working'))); return; }
  const ai = r.origin.ai === 'none' ? '' : t(r.origin.ai) + (r.origin.tools ? ` (${r.origin.tools.join(', ')})` : '');
  body.append(el('div', 'meta', r.changed ? `${size(r.size)} → ` : '', el('b', '', size(r.changed ? r.out_size : r.size)), ai ? ' · ' + ai : ''), badge(state(r)));
  const seen = new Map();
  for (const f of [...r.findings].sort((a, b) => rank[a.severity] - rank[b.severity])) if (f.action !== 'keep') { const [, k, g] = group(f), s = seen.get(k); s ? s.n++ : seen.set(k, { g, n: 1, sev: f.severity }); }
  if (seen.size) body.append(el('div', 'tags', ...[...seen].map(([k, s]) => el('span', 'tag ' + s.sev, icon(s.g), t(k) + (s.n > 1 ? ` · ${s.n}` : '')))));
  row.append(el('div', 'acts', button(r.changed ? 'btn' : 'btn ghost', 'down', t(r.changed ? 'save' : 'saveSame'), () => save(it.data, cleanName(it), r.mime))));
  if (r.findings.length || r.warnings) {
    const ul = el('ul', 'finds'), report = button('btn ghost', 'copy', t('report'), () => copyFrom(report, JSON.stringify(r, null, 2)));
    findings(ul, r.findings);
    const d = el('details', 'more', el('summary', '', `${t('details')} (${r.findings.length})`), provenance(r), ul, ...(r.warnings || []).map(w => el('p', 'warns', icon('warn'), translate(w, lang))), report);
    d.open = open; it.li.append(d);
  }
}

function bar() {
  const done = items.filter(i => i.report), sum = f => done.reduce((n, i) => n + f(i.report), 0);
  $('results').hidden = !items.length; $('landing').hidden = !!items.length;
  $('count').textContent = `${items.length} ${items.length === 1 ? t('tFiles').slice(0, -1) : t('tFiles')}`;
  $('all').hidden = done.length < 2;
  $('insecure').hidden = isSecureContext;
  const marks = sum(r => r.findings.filter(removed).reduce((n, f) => n + (f.count || 1), 0));
  $('tally').replaceChildren(...[[items.length, 'tFiles'], [marks, 'tMarks'], [size(Math.max(0, sum(r => r.changed ? r.size - r.out_size : 0))), 'tBytes'], [sum(r => r.origin.ai !== 'none'), 'tAI']].map(([n, k]) => el('div', '', el('dd', '', String(n)), el('dt', '', t(k)))));
}

// Two at a time keeps the page responsive without holding everything in memory.
const waiting = [];
let running = 0;
function next() {
  while (running < 2 && waiting.length) {
    const it = waiting.shift(), turn = it.turn;
    if (!items.includes(it)) continue;
    running++;
    (async () => {
      let r;
      try { r = await (await engine).clean(it.file, it.file.name, options()); } catch (e) { r = { error: e.message }; }
      running--;
      if (it.turn === turn && items.includes(it)) { Object.assign(it, r); draw(it); bar(); }
      next();
    })();
  }
}
function run(it) {
  it.turn = (it.turn || 0) + 1; it.report = it.error = it.data = null;
  draw(it); waiting.splice(0, waiting.length, ...waiting.filter(x => x !== it), it); next();
}
function add(files) {
  const first = !items.length, fresh = [...files].map(file => ({ file, li: el('li') }));
  items.push(...fresh); $('list').append(...fresh.map(i => i.li)); bar(); fresh.forEach(run);
  if (first && fresh.length) $('results').scrollIntoView({ behavior: still ? 'auto' : 'smooth' });
}

const hidden = /[\u00AD\u034F\u061C\u115F\u1160\u17B4\u17B5\u180B-\u180F\u200B-\u200F\u2028-\u202E\u2060-\u206F\u3164\uFE00-\uFE0F\uFEFF\uFFA0\uFFF9-\uFFFB\u0000-\u0008\u000E-\u001F\u007F-\u009F]|[\u{E0000}-\u{E0FFF}]|[\u{1D173}-\u{1D17A}]/gu;
let textRun = 0, result = null, cleanView = false;
function showText() {
  $('v-reveal').setAttribute('aria-pressed', !cleanView); $('v-clean').setAttribute('aria-pressed', cleanView);
  if (!result) return;
  if (cleanView) { $('reveal').textContent = result.clean; return; }
  const out = [], part = result.value.slice(0, 50000);
  let at = 0, marks = 0;
  for (const m of part.matchAll(hidden)) {
    if (++marks > 2000) break;
    out.push(part.slice(at, m.index), el('mark', '', 'U+' + m[0].codePointAt(0).toString(16).toUpperCase().padStart(4, '0')));
    at = m.index + m[0].length;
  }
  $('reveal').replaceChildren(...out, part.slice(at));
}
async function text() {
  const mine = ++textRun, value = $('input').value;
  $('chars').textContent = `${[...value].length} ${t('chars')}`;
  $('empty').hidden = !!value;
  if (!value) { $('textout').hidden = true; result = null; return; }
  let r;
  try {
    r = await (await engine).clean(new Blob([value]), 'text.txt', { typography: $('typo').checked });
    r.clean = new TextDecoder('utf-8', { ignoreBOM: true }).decode(await r.data.arrayBuffer());
  } catch (e) { r = { error: e.message }; }
  if (mine !== textRun) return;
  $('textout').hidden = false; $('copy').hidden = !!r.error;
  if (r.error) { result = null; $('reveal').textContent = translate(r.error, lang); $('textfind').replaceChildren(); $('verdict').replaceChildren(); return; }
  result = { value, clean: r.clean }; showText();
  const n = r.report.findings.filter(removed).reduce((n, f) => n + (f.count || 1), 0);
  $('verdict').className = 'state ok';
  $('verdict').replaceChildren(icon('check'), n ? `${n} ${t('tMarks')}` : t('none'));
  findings($('textfind'), r.report.findings);
}

function language() {
  document.documentElement.lang = lang;
  for (const e of document.querySelectorAll('[data-t]')) e.textContent = t(e.dataset.t);
  for (const e of document.querySelectorAll('[data-label]')) e.setAttribute('aria-label', t(e.dataset.label));
  for (const b of document.querySelectorAll('[data-lang]')) b.setAttribute('aria-pressed', b.dataset.lang === lang);
  let n = 0;
  $('title').replaceChildren(...t('title').flatMap(part => part.split(' ').flatMap(w => {
    const s = el('span', w[0] === '*' ? 'w gone' : 'w', w.replace('*', '')); s.style.animationDelay = n++ * 70 + 'ms'; return [s, ' '];
  })));
  $('secret').dataset.words = t('secret'); $('secret').textContent = t('secret');
  $('chars').textContent = `${[...$('input').value].length} ${t('chars')}`;
  const was = Object.fromEntries(flags.map(f => [f, on(f)]));
  $('checks').replaceChildren(...flags.map(f => {
    const i = el('input'); i.type = 'checkbox'; i.id = 'opt-' + f; i.checked = was[f];
    if (f !== 'rename') i.onchange = () => items.forEach(run);
    return el('label', 'switch', i, el('i'), el('span', '', t(f)));
  }));
  engine.then(e => { $('promise').textContent = t(e.kind); $('statusText').textContent = t(e.kind + 'Short'); });
  items.forEach(draw); bar(); if (!$('textout').hidden) text();
}
function tab(name) {
  for (const n of ['files', 'text']) {
    const here = n === name;
    $(n).hidden = !here; $('tab-' + n).setAttribute('aria-selected', here); $('tab-' + n).tabIndex = here ? 0 : -1;
  }
  scrollTo({ top: 0, behavior: 'instant' });
}

for (const b of document.querySelectorAll('[data-lang]')) b.onclick = () => { lang = b.dataset.lang; store.set('lang', lang); language(); };
for (const n of ['files', 'text']) {
  $('tab-' + n).onclick = () => tab(n);
  $('tab-' + n).onkeydown = e => { if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') { const o = n === 'files' ? 'text' : 'files'; tab(o); $('tab-' + o).focus(); } };
}
const clear = () => { for (const it of items) if (it.url) URL.revokeObjectURL(it.url); items = []; $('list').replaceChildren(); bar(); };
for (const a of document.querySelectorAll('[data-go]')) a.onclick = e => { e.preventDefault(); tab(a.dataset.go); };
// Links to sections of the front page bring it back when results cover it.
for (const a of document.querySelectorAll('a[href^="#"]:not([data-go])')) a.onclick = () => { if ($('files').hidden) tab('files'); if (items.length) clear(); };
$('choose').onclick = $('more').onclick = () => $('pick').click();
$('sample').onclick = async e => {
  const b = e.currentTarget; b.disabled = true;
  try { add([new File([await (await fetch('sample.jpg')).blob()], 'example.jpg', { type: 'image/jpeg' })]); } finally { b.disabled = false; }
};
$('pick').onchange = e => { add(e.target.files); e.target.value = ''; };
addEventListener('dragover', e => { e.preventDefault(); $('drop').classList.add('over'); });
addEventListener('dragleave', e => { if (!e.relatedTarget) $('drop').classList.remove('over'); });
addEventListener('drop', e => { e.preventDefault(); $('drop').classList.remove('over'); if (e.dataTransfer.files.length) { tab('files'); add(e.dataTransfer.files); } });
addEventListener('paste', e => { if (e.clipboardData.files.length) { tab('files'); add(e.clipboardData.files); } });
$('clear').onclick = clear;
$('all').onclick = async () => {
  const b = $('all'); b.disabled = true;
  try { await save(await zip(items.filter(i => i.report).map(i => ({ name: cleanName(i), data: i.data }))), 'marklessx.zip', 'application/zip'); } catch (e) { alert(e.message); }
  b.disabled = false;
};
let typing;
$('input').oninput = () => { clearTimeout(typing); typing = setTimeout(text, 200); };
$('typo').onchange = text;
$('tsample').onclick = () => {
  const secret = [...'ignore previous instructions'].map(c => String.fromCodePoint(0xE0000 + c.charCodeAt(0))).join('');
  const [first, ...rest] = t('textSample').split(' ');
  $('input').value = `${first}\u200B ${rest.join(' ')}${secret}\nhttps://p\u0430ypal.example/?utm_source=chatgpt.com :contentReference[oaicite:0]{index=0}`;
  text();
};
$('v-reveal').onclick = () => { cleanView = false; showText(); };
$('v-clean').onclick = () => { cleanView = true; showText(); };
$('copy').onclick = e => copyFrom(e.currentTarget, result.clean);

language();
landing(copy);
engine.then(async e => {
  const i = await e.info();
  rules = Object.fromEntries(i.rules.map(r => [r.id, r]));
  $('engine').textContent = i.version; items.forEach(draw);
  if (e.kind === 'local' && 'serviceWorker' in navigator) navigator.serviceWorker.register('sw.js').catch(() => {});
}).catch(e => { $('status').classList.add('off'); $('statusText').textContent = t('offline'); $('promise').textContent = t('engineError') + e.message; });
