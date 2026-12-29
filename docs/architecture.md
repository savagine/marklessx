# Architecture

```
marklessx.go          public API: Inspect, Clean and their streaming versions
internal/core         source access, output plans, findings, rule catalogue
internal/formats      one handler per container format
internal/meta         EXIF, XMP, IPTC and key/value metadata; AI tool names
internal/c2pa         JUMBF, CBOR and COSE; signature and hash checks
internal/textmark     hidden characters, payload decoding, look-alikes
internal/pixelmark    read-only detection of public pixel watermarks
internal/{cli,server,mcp,webui,output,fsop,i18n}
cmd/marklessx         the program
cmd/wasm              the engine for JavaScript
```

## One pass for reading and writing

A handler receives a random-access source, reports findings and returns a *plan*: a list of ranges to copy from the source, plus a few literal bytes. `inspect` uses the findings, `clean` writes the plan. Because the same code decides both, they cannot disagree.

Plans keep memory low, since a video is never loaded, and guarantee that media is copied and not re-encoded. The plan can also be read as if it were the output file, so the result is inspected before a single byte is written.

## Formats with offsets

- **MP4, MOV, HEIF.** Removing a box moves the media, so chunk and item offsets are rewritten. Fragmented files are full of relative offsets: there, boxes become empty space of the same size.
- **Matroska.** Elements become `Void` elements of the same size, which keeps the seek index valid.
- **H.264 and H.265.** Encoder messages inside the stream are overwritten byte for byte.
- **TIFF and raw.** Edited in place without moving anything.
- **PDF.** Parsed and written again from the live objects, so earlier revisions disappear. Streams are copied without recompressing, except those that change.

## Text

Invisible characters are judged in context. Joiners stay in emoji and in scripts that need them, variation selectors stay after characters that accept them, and no-break spaces stay. Look-alike letters are replaced only inside words that mix them with Latin letters.

## Untrusted input

Every length is checked before use and nesting is capped, because Go cannot recover from a stack overflow. Loops that depend on the input account for their work with `Ctx.Spend`; a file that needs far more than its size justifies is rejected. A handler that fails returns an error for that file only.

Anything that is copied without being understood goes through `Ctx.Partial`, which stops the result from being called verified. Findings are limited per kind, so a flood of harmless ones cannot hide a serious one.

`internal/formats/hostile_test.go` holds small files built to exhaust memory, stack or time, and the fuzz target in `marklessx_test.go` covers the whole engine.

## Adding a format

1. Write `processX(*core.Ctx) (*core.Plan, error)` in `internal/formats`.
2. Register it and add its signature to `Detect` in `formats.go`.
3. Add a small file to `scripts/testdata.sh` and an entry to `expected` in `marklessx_test.go`. That gives you verification, idempotence, leak and corruption tests.
4. Run `make docs`.
