// Everything that only decorates or explains: none of it touches your files.
const $ = id => document.getElementById(id);
export const still = matchMedia('(prefers-reduced-motion:reduce)').matches;
export const icon = name => {
  const s = document.createElementNS('http://www.w3.org/2000/svg', 'svg'), u = document.createElementNS('http://www.w3.org/2000/svg', 'use');
  s.setAttribute('class', 'i'); u.setAttribute('href', '#i-' + name); s.append(u); return s;
};
const el = (tag, cls, text) => { const e = document.createElement(tag); if (cls) e.className = cls; if (text !== undefined) e.textContent = text; return e; };

// Runs step(time) on every frame while the element is on screen.
function onScreen(target, step) {
  let frame = 0, visible = false;
  const loop = t => { step(t); if (visible && !still) frame = requestAnimationFrame(loop); };
  new IntersectionObserver(([e]) => { cancelAnimationFrame(frame); visible = e.isIntersecting; if (visible) frame = requestAnimationFrame(loop); }).observe(target);
}
function fit(canvas) {
  const d = Math.min(devicePixelRatio || 1, 2), w = canvas.clientWidth, h = canvas.clientHeight;
  if (canvas.width !== Math.round(w * d) || canvas.height !== Math.round(h * d)) { canvas.width = Math.round(w * d); canvas.height = Math.round(h * d); }
  const g = canvas.getContext('2d'); g.setTransform(d, 0, 0, d, 0, 0); g.clearRect(0, 0, w, h);
  return [g, w, h];
}

// Scraps of metadata surface behind the hero, then break up and drift away.
function ghosts() {
  const cv = $('ghosts'), hero = $('hero');
  const words = ['GPS 43.20278 N', 'SN AX-0042-7719', 'Artist: Alex', 'c2pa.manifest', 'U+200B', 'Model: X100', 'trainedAlgorithmicMedia', 'prompt: a moon', 'DateTimeOriginal', 'xmp:CreatorTool', 'rsidR="00AB12CD"', 'Seed: 1234', 'jumb', 'U+E0041', 'Lavf60.16', 'moov/udta'];
  const live = [];
  let nextAt = 0, k = 0;
  const born = (t, w, h) => {
    const text = words[k++ % words.length], tw = text.length * 7.3, box = hero.getBoundingClientRect();
    const solid = [...hero.querySelectorAll('.copy,.scanner')].map(e => e.getBoundingClientRect());
    for (let n = 0; n < 30; n++) {
      const x = 14 + Math.random() * (w - tw - 28), y = 24 + Math.random() * (h - 40);
      const free = solid.every(r => x + tw < r.left - box.left - 12 || x > r.right - box.left + 12 || y < r.top - box.top - 10 || y - 14 > r.bottom - box.top + 10) && live.every(o => Math.abs(o.y - y) > 26 || Math.abs(o.x - x) > 170);
      if (free) { live.push({ text, x, y, t, bits: [...text].map(() => [Math.random() - .5, Math.random(), Math.random()]) }); return; }
    }
  };
  onScreen(cv, t => {
    const [g, w, h] = fit(cv);
    if (still) return;
    if (t > nextAt && live.length < 11) { born(t, w, h); nextAt = t + 420; }
    g.font = '12px ui-monospace,Menlo,Consolas,monospace';
    for (let i = live.length - 1; i >= 0; i--) {
      const o = live[i], age = (t - o.t) / 1000;
      if (age > 6.5) { live.splice(i, 1); continue; }
      [...o.text].forEach((c, n) => {
        const [dx, dy, late] = o.bits[n], typed = Math.min(1, Math.max(0, age * 22 - n)), out = Math.max(0, Math.min(1, (age - 3.6 - late * 1.3) / 1.4));
        if (!typed || out === 1) return;
        g.fillStyle = `rgb(255 255 255/${.27 * typed * (1 - out)})`;
        const x = o.x + n * 7.3 + dx * 34 * out * out, y = o.y - dy * 40 * out * out;
        if (out > .45) { g.beginPath(); g.arc(x + 3, y - 4, 1.5 * (1 - out) + .4, 0, 7); g.fill(); } else g.fillText(c, x, y);
      });
    }
  });
}

// Dot matrix in the footer. The word is solid until light passes: the X breaks up.
function tide(word) {
  const cv = $('mark'), pointer = { x: -999, y: -999, a: 0, to: 0 }, waves = [];
  let size = '', dots = [];
  const build = (w, h) => {
    const gap = w < 620 ? 5.5 : 8, cols = Math.floor(w / gap), rows = Math.floor(h / gap), o = document.createElement('canvas'), S = 4;
    o.width = cols * S; o.height = rows * S;
    const g = o.getContext('2d', { willReadFrequently: true });
    let px = rows * S * .74;
    const font = () => { g.font = `700 ${px}px "Space Grotesk",sans-serif`; };
    font();
    const wide = g.measureText(word).width, room = o.width * (w < 620 ? .92 : .66);
    if (wide > room) { px *= room / wide; font(); }
    g.fillStyle = '#fff'; g.textBaseline = 'middle';
    const start = (o.width - g.measureText(word).width) / 2, last = start + g.measureText(word.slice(0, -1)).width;
    g.fillText(word, start, o.height * .53);
    const data = g.getImageData(0, 0, o.width, o.height).data;
    dots = [];
    for (let j = 0; j < rows; j++) for (let i = 0; i < cols; i++) {
      let sum = 0;
      for (let y = 0; y < S; y++) for (let x = 0; x < S; x++) sum += data[((j * S + y) * o.width + i * S + x) * 4 + 3];
      dots.push([(i + .5) * gap, (j + .5) * gap, sum / (S * S * 255), Math.random(), i * S > last, gap]);
    }
  };
  document.fonts?.ready.then(() => { size = ''; });
  cv.onpointermove = e => { const r = cv.getBoundingClientRect(); pointer.x = e.clientX - r.left; pointer.y = e.clientY - r.top; pointer.to = 1; };
  cv.onpointerleave = () => { pointer.to = 0; };
  cv.onpointerdown = e => { const r = cv.getBoundingClientRect(); waves.push([e.clientX - r.left, e.clientY - r.top, performance.now()]); };
  onScreen(cv, t => {
    const [g, w, h] = fit(cv);
    if (size !== w + 'x' + h) { size = w + 'x' + h; build(w, h); }
    pointer.a += (pointer.to - pointer.a) * .08;
    while (waves.length && t - waves[0][2] > 1900) waves.shift();
    const s = still ? 2 : t / 1000;
    g.fillStyle = '#fff';
    for (const [x, y, cover, seed, x9, gap] of dots) {
      const band = Math.sin(x * .0075 - s * .8 + y * .016);
      let light = band > 0 ? band ** 8 * .55 : 0;
      if (pointer.a > .01) light += pointer.a * Math.exp(-((x - pointer.x) ** 2 + (y - pointer.y) ** 2) / 4200);
      for (const [a, b, t0] of waves) { const age = (t - t0) / 1900, d = Math.hypot(x - a, y - b) - age * 820; light += (1 - age) * Math.exp(-d * d / 460); }
      const edge = 1 - Math.abs(y / h - .5) * 1.7;
      let r, alpha, px = x, py = y;
      if (cover > .08) {
        const broken = x9 ? Math.max(0, Math.min(1, (Math.sin(s * .55) * .5 + .62) * 1.5 - seed * 1.25 - .1)) : 0;
        r = gap * .43 * cover ** .6 * (1 - broken * .55); alpha = (.52 + .48 * Math.min(1, light)) * (1 - broken * .72);
        px += broken * (seed - .35) * 26; py -= broken * seed * 20;
      } else { r = gap * (.1 + .13 * Math.min(1, light)); alpha = (.1 + .5 * Math.min(1, light)) * Math.max(0, edge); }
      if (alpha < .02) continue;
      g.globalAlpha = alpha; g.beginPath(); g.arc(px, py, r, 0, 7); g.fill();
    }
    g.globalAlpha = 1;
  });
}

function compare() {
  const box = $('compare'), input = $('slide');
  let touched = false;
  const set = v => box.style.setProperty('--x', v + '%');
  input.oninput = () => { touched = true; set(input.value); };
  set(input.value);
  onScreen(box, t => { if (!touched && !still) { const v = 56 + Math.sin(t / 1500) * 20; input.value = v; set(v); } });
}

const glyphs = '0123456789ABCDEFXZ#*/·';
// Turns text into its erased form letter by letter, and back again.
function scramble(node, full, blank) {
  let from = full, to = blank, start = 0;
  onScreen(node, t => {
    if (!start) start = t + 1800;
    const p = (t - start) / 900;
    if (p < 0) return;
    if (p >= 1) { node.textContent = to; [from, to] = [to, from]; start = t + 2600; return; }
    node.textContent = [...to].map((c, i) => i / to.length < p - .25 ? c : i / to.length < p ? glyphs[Math.floor(Math.random() * glyphs.length)] : from[i] ?? ' ').join('');
  });
}

function scenes() {
  scramble($('coord'), '43.20278 N  4.81861 W', '––.––––– ·  –.––––– ·');
  scramble($('serial'), 'SN AX-0042-7719', 'SN ············');
  const bars = $('codebar'), widths = '1213122131231213212312132113221312';
  bars.append(...[...widths].map(w => el('i', 'b' + w)));
  const track = $('track');
  track.append(...Array.from({ length: 30 }, (_, i) => { const b = el('i', i % 7 === 3 ? 'gps' : ''); b.style.height = 18 + Math.abs(Math.sin(i * 1.7) * 60) + '%'; return b; }));
  if (still) return;
  setInterval(() => { for (const b of bars.children) b.classList.toggle('off', Math.random() > .72); }, 1500);
  // Hidden characters pop up inside an innocent sentence.
  const line = $('secret'), codes = ['U+200B', 'U+E0069', 'U+202E', 'U+FE0F'];
  let n = 0;
  setInterval(() => {
    const words = line.dataset.words?.split(' ');
    if (!words) return;
    n = (n + 1) % (codes.length + 2);
    line.replaceChildren(...words.flatMap((w, i) => [w, i < n && i < codes.length ? el('mark', '', codes[i]) : ' ']));
  }, 900);
}

const commands = {
  Terminal: [['ps', 'marklessx photo.jpg'], ['', 'photo.jpg  jpeg · 43.3 KB'], ['hi', '  high   Location'], ['cm', '         43.20278N, 4.81861W'], ['hi', '  high   Serial number or unique device ID'], ['cm', '         AX-0042-7719'], ['ps', 'marklessx clean photo.jpg'], ['gd', '  Cleaned and verified  photo.clean.jpg'], ['ps cur', '']],
  'GitHub Action': [['cm', '# .github/workflows/check.yml'], ['', '- uses: savagine/marklessx@v0.1.0'], ['', '  with:'], ['', '    paths: |'], ['', '      docs'], ['', '      assets'], ['', '    fail-on: medium']],
  API: [['ps', 'marklessx serve'], ['ps', "curl --data-binary @photo.jpg \\\n  'http://127.0.0.1:8017/api/v1/clean?name=photo.jpg' \\\n  -o photo.clean.jpg"], ['cm', '# OpenAPI: /api/v1/openapi.json']],
  MCP: [['', '{\n  "mcpServers": {\n    "marklessx": {\n      "command": "marklessx",\n      "args": ["mcp", "--root", "/path/to/allow"]\n    }\n  }\n}']],
  JavaScript: [['', "import { clean } from 'marklessx';"], ['', ''], ['', "const { data, report } = await clean(photo, 'photo.jpg');"], ['', "if (report.verified) await writeFile('photo.clean.jpg', data);"]],
};
function terminal(copy) {
  const tabs = $('termtabs'), body = $('termbody');
  let now = 'Terminal';
  const show = name => {
    now = name;
    for (const b of tabs.children) { b.setAttribute('aria-selected', b.textContent === name); b.tabIndex = b.textContent === name ? 0 : -1; }
    body.replaceChildren(...commands[name].map(([cls, text], i) => { const s = el('span', cls, text); s.style.animationDelay = i * 70 + 'ms'; return s; }));
  };
  tabs.append(...Object.keys(commands).map(name => { const b = el('button', '', name); b.type = 'button'; b.setAttribute('role', 'tab'); b.onclick = () => show(name); return b; }));
  tabs.onkeydown = e => { const d = { ArrowRight: 1, ArrowLeft: -1 }[e.key]; if (d) { const all = [...tabs.children], b = all[(all.indexOf(document.activeElement) + d + all.length) % all.length]; b.click(); b.focus(); } };
  $('termcopy').onclick = async e => {
    const b = e.currentTarget, code = commands[now], typed = code.filter(([c, t]) => c.startsWith('ps') && t);
    await copy((typed.length ? typed : code).map(([, t]) => t).join('\n'));
    b.classList.add('done'); b.replaceChildren(icon('check')); setTimeout(() => { b.classList.remove('done'); b.replaceChildren(icon('copy')); }, 1400);
  };
  show(now);
}

export function landing(copy) {
  const formats = [['image', 'JPEG PNG WebP HEIC AVIF GIF TIFF JXL RAW SVG'], ['film', 'MP4 MOV MKV WebM AVI'], ['wave', 'MP3 WAV FLAC OGG M4A'], ['pages', 'PDF DOCX XLSX PPTX ODT EPUB ZIP'], ['text', 'HTML Markdown TXT JSON']].flatMap(([k, s]) => s.split(' ').map(n => [k, n]));
  $('ticker').append(...[...formats, ...formats].map(([k, n]) => { const s = el('span'); s.append(icon(k), n); return s; }));
  const hero = $('hero');
  hero.onpointermove = e => { const r = hero.getBoundingClientRect(); hero.style.setProperty('--mx', e.clientX - r.left + 'px'); hero.style.setProperty('--my', e.clientY - r.top + 'px'); hero.classList.add('lit'); };
  hero.onpointerleave = () => hero.classList.remove('lit');
  $('bento').onpointermove = e => { const c = e.target.closest('.cell'); if (c) { const r = c.getBoundingClientRect(); c.style.setProperty('--sx', e.clientX - r.left + 'px'); c.style.setProperty('--sy', e.clientY - r.top + 'px'); } };
  if (!still) {
    const io = new IntersectionObserver(es => { for (const e of es) if (e.isIntersecting) { e.target.classList.add('in'); io.unobserve(e.target); setTimeout(() => { e.target.classList.remove('reveal', 'in'); e.target.style.transitionDelay = ''; }, 1100); } }, { rootMargin: '0px 0px -8% 0px' });
    document.querySelectorAll('.head,.compare,.cell,.steps li,.facts,.term').forEach((e, i) => { e.classList.add('reveal'); e.style.transitionDelay = i % 3 * 70 + 'ms'; io.observe(e); });
  }
  ghosts(); compare(); scenes(); terminal(copy); tide('MARKLESSX');
}
