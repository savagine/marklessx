# marklessx

Finds and removes hidden metadata, C2PA manifests, AI markers and invisible text from photos, video, audio, documents and plain text. It is the [MarklessX](https://github.com/savagine/marklessx) engine compiled to WebAssembly: everything runs in your process, in Node.js 20+ or the browser, with no dependencies.

```js
import { readFile, writeFile } from 'node:fs/promises';
import { inspect, clean, cleanText } from 'marklessx';

const photo = await readFile('photo.jpg');
const report = await inspect(photo, 'photo.jpg');
console.log(report.origin.ai, report.findings);

const { data, report: result } = await clean(photo, 'photo.jpg');
if (result.verified) await writeFile('photo.clean.jpg', data);

await cleanText('He\u200bllo'); // "Hello"
```

Media is never re-encoded. Watermarks inside pixels or sound, such as SynthID, are not removed.

The first call loads about 9 MB of WebAssembly (2.4 MB compressed). Calls are synchronous inside the engine, so use a worker for large files in a browser. If your bundler moves the `.wasm` file, pass it yourself: `await load(fetch(url))`.
