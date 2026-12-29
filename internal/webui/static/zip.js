// Builds an uncompressed ZIP file, so that many results are one download.
const table = Uint32Array.from({ length: 256 }, (_, n) => { for (let k = 0; k < 8; k++) n = n & 1 ? 0xEDB88320 ^ (n >>> 1) : n >>> 1; return n; });
function crc32(b) { let c = -1; for (let i = 0; i < b.length; i++) c = table[(c ^ b[i]) & 255] ^ (c >>> 8); return ~c >>> 0; }

function record(signature, fields) {
  const b = new DataView(new ArrayBuffer(4 + fields.reduce((n, [size]) => n + size, 0)));
  b.setUint32(0, signature, true);
  let at = 4;
  for (const [size, v] of fields) { size === 2 ? b.setUint16(at, v, true) : b.setUint32(at, v, true); at += size; }
  return b.buffer;
}

// files is a list of { name, data: Blob }. Repeated names get a number.
export async function zip(files) {
  const parts = [], index = [], used = new Set();
  let offset = 0, indexSize = 0;
  for (const { name, data } of files) {
    let n = name;
    for (let i = 2; used.has(n); i++) n = name.replace(/(\.[^.]*)?$/, ` (${i})$1`);
    used.add(n);
    const path = new TextEncoder().encode(n), sum = crc32(new Uint8Array(await data.arrayBuffer()));
    // version, UTF-8 names, stored, 1980-01-01
    const common = [[2, 20], [2, 0x800], [2, 0], [2, 0], [2, 0x21], [4, sum], [4, data.size], [4, data.size], [2, path.length], [2, 0]];
    const head = record(0x04034B50, common);
    parts.push(head, path, data);
    const entry = record(0x02014B50, [[2, 20], ...common, [2, 0], [2, 0], [2, 0], [4, 0], [4, offset]]);
    index.push(entry, path);
    indexSize += entry.byteLength + path.length;
    offset += head.byteLength + path.length + data.size;
  }
  if (offset + indexSize > 0xFFFFFFFF || files.length > 0xFFFF) throw new Error('too large for one ZIP file');
  return new Blob([...parts, ...index, record(0x06054B50, [[2, 0], [2, 0], [2, files.length], [2, files.length], [4, indexSize], [4, offset], [2, 0]])], { type: 'application/zip' });
}
