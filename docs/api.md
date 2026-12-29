# API

## HTTP

`marklessx serve` listens on `127.0.0.1:8017`. The full description is at `/api/v1/openapi.json`.

```sh
curl --data-binary @photo.jpg 'http://127.0.0.1:8017/api/v1/inspect?name=photo.jpg'
curl --data-binary @photo.jpg 'http://127.0.0.1:8017/api/v1/clean?name=photo.jpg' -o photo.clean.jpg
```

`clean` answers with the file. Ask for `Accept: multipart/form-data` to get a `report` part and a `file` part, or `Accept: application/json` for the report and the data in base64. Query options: `deep`, `strict`, `typography`, `keep`, `disclose`.

Security:

- The server refuses to listen on other addresses without `--token` (or `MARKLESSX_TOKEN`), unless you add `--public`.
- Requests from other websites, and requests with an unexpected host name, are rejected.
- Files are held in memory while they are processed and never written to disk. `--max-bytes` limits their size.
- `--tls` serves HTTPS with a certificate made at start-up. Browsers warn about it once; compare its fingerprint with the one printed in the terminal. Use `--tls-cert` and `--tls-key` for a real certificate. Visitors who arrive over HTTP on the same port are sent to HTTPS.

## Go

```go
import "github.com/savagine/marklessx"

report, err := marklessx.Inspect(data, "photo.jpg", marklessx.Options{})
clean, result, err := marklessx.Clean(data, "photo.jpg", marklessx.Options{Keep: []string{"icc"}})
if err == nil && result.Verified {
	// use clean
}
```

For large files, `InspectReader` and `CleanReader` take an `io.ReaderAt` and read only what they need:

```go
res, err := marklessx.CleanReader(f, size, "video.mp4", marklessx.Options{})
_, err = res.WriteTo(out)
```

## JavaScript

See the [package README](../npm/README.md).

## Report

```json
{
  "format": "jpeg",
  "size": 1057,
  "findings": [
    { "rule": "privacy.location", "category": "privacy", "severity": "high", "action": "remove",
      "where": "APP1 EXIF", "detail": "40.44611N, 3.68333W" }
  ],
  "origin": { "ai": "none" },
  "changed": true,
  "verified": true,
  "out_size": 829
}
```

`origin.ai` is `declared` when the file says it is AI content, `indicated` when it names an AI tool, and `none` otherwise. `none` is not evidence of human origin. `incomplete` appears when part of the file could not be read. `detail` comes from the file: treat it as untrusted input.
