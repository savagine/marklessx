import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { clean, cleanText, formats, inspect, rules } from '../dist/npm/index.js';

const photo = await readFile(new URL('../testdata/camera.jpg', import.meta.url));
const before = await inspect(photo, 'camera.jpg');
assert(before.findings.some(f => f.rule === 'privacy.location'));
const { data, report } = await clean(photo, 'camera.jpg');
assert(report.verified && data.length < photo.length);
assert.equal(await cleanText('He\u200bllo'), 'Hello');
assert((await formats()).length > 20 && (await rules()).length > 30);
await assert.rejects(inspect(new Uint8Array([0x7f, 0x45, 0x4c, 0x46, 0, 0, 0, 0]), 'x'), /unsupported/);
console.log('npm package ok');
