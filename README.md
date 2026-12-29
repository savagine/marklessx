<p align="center"><img src="internal/webui/static/icon.svg" width="72" alt=""></p>
<h1 align="center">MarklessX</h1>
<p align="center">See and remove the hidden data in your files: location, serial numbers, author names, AI prompts, C2PA manifests and invisible text.</p>
<p align="center"><a href="README.es.md">Español</a> · <a href="docs/usage.md">Usage</a> · <a href="docs/api.md">API</a> · <a href="docs/formats.md">Formats</a> · <a href="docs/comparison.md">Comparison</a></p>

MarklessX is a single program with no dependencies. It works on photos, video, audio, PDF, Office files, e-books, web pages and plain text, and everything stays on your machine.

```console
$ marklessx photo.jpg
photo.jpg  jpeg · 1.0 KB
  high   Serial number or unique device ID
         APP1 EXIF · BodySerialNumber: SN123456
  high   Location
         APP1 EXIF · 40.44611N, 3.68333W
  medium Camera or device
         APP1 EXIF · Make: Canon
  …

$ marklessx clean photo.jpg
  Cleaned and verified: 1.0 KB → 829 B  photo.clean.jpg
```

- **Nothing is re-encoded.** Metadata is cut out of the container and the media bytes are copied as they are. Decoded pixels, frames and samples stay identical.
- **Every result is checked.** The clean copy is inspected again before it is written. If something is left, or part of a file could not be read, you are told.
- **It reads what it removes.** Prompts, hidden messages and C2PA manifests are decoded. C2PA signatures and hashes are verified natively.
- **It scales.** A 1 GB video is cleaned using about 13 MB of memory.

## Install

Linux, macOS and BSD:

```sh
curl -fsSL https://raw.githubusercontent.com/savagine/marklessx/main/scripts/install.sh | sh
```

Windows (PowerShell):

```powershell
irm https://raw.githubusercontent.com/savagine/marklessx/main/scripts/install.ps1 | iex
```

With Go 1.24 or later: `go install github.com/savagine/marklessx/cmd/marklessx@latest`. With Docker: `docker run --rm -v "$PWD:/work" ghcr.io/savagine/marklessx inspect .`. Binaries for 18 platforms are on the [releases page](https://github.com/savagine/marklessx/releases).

## Ways to use it

| | |
| --- | --- |
| **Command line** | `marklessx inspect`, `clean`, `check`, `verify`, `compare`, with pipes, folders and JSON output |
| **Web page** | [savagine.github.io/marklessx](https://savagine.github.io/marklessx/) runs the engine in your browser with WebAssembly. No upload, works offline |
| **Local server** | `marklessx serve` starts the same page and an [HTTP API](docs/api.md), with HTTPS if you want it |
| **GitHub Action** | Fails a build when files carry marks, with annotations and SARIF |
| **Git hook** | `marklessx hook install`, or through [pre-commit](docs/usage.md#pre-commit) |
| **Folder watcher** | `marklessx watch inbox -o clean` |
| **AI assistants** | `marklessx mcp` is an [MCP server](docs/usage.md#mcp) |
| **Go library** | `import "github.com/savagine/marklessx"` |
| **JavaScript** | The [`marklessx`](npm/README.md) package for Node.js and browsers |

![The web page showing the findings of a photo](docs/web.png)

### GitHub Action

```yaml
- uses: savagine/marklessx@v0.1.0
  with:
    paths: |
      docs
      assets
    fail-on: medium
```

### Common commands

```sh
marklessx clean *.jpg -o clean/          # copies into a folder
marklessx clean -i --backup .orig a.pdf  # in place, keeping the original
pbpaste | marklessx clean | pbcopy       # text through a pipe
marklessx clean --keep tags song.mp3
marklessx clean --rename *.png -o share/   # neutral file names too
marklessx verify photo.jpg               # check Content Credentials
marklessx inspect --deep image.png       # also look for known pixel watermarks
```

## What it does not do

**It does not remove watermarks inside pixels, sound or wording.** SynthID and similar marks are part of the content, survive metadata removal, and can only be read reliably with their owner's detector. MarklessX reports the ones it can recognise (`--deep`) and those that a C2PA manifest declares, and leaves them alone. Tools that promise to break them by changing low bits only damage the image.

A clean file is therefore not proof that something was made by a person, and `inspect` finding nothing does not mean there is no AI. The absence of a mark says nothing.

Other known limits:

- Camera raw files keep the model and maker notes, which can include a serial number, because converters need them.
- Compressed audio frames can contain the name of the encoder library, for example `Lavc`. Removing it would mean editing the audio.
- C2PA checks cover integrity. The signer is shown but not matched against a trust list.
- Encrypted PDFs are refused.
- Visible logos and watermarks are out of scope.

## Responsible use

Removing your location and serial number before you publish a photo is good practice. Removing an AI label to pass content off as something else is not, and may break the law or a platform's rules: the EU AI Act and China's labelling measures, for example, set transparency duties for AI-generated content. You are responsible for the disclosures your work needs.

To drop private data and keep the disclosure, use `--keep c2pa` or `--disclose ai`, which writes a minimal standard label and nothing else.

## Documentation

[Usage](docs/usage.md) · [HTTP, Go and JavaScript API](docs/api.md) · [Formats](docs/formats.md) · [Rules](docs/rules.md) · [Architecture](docs/architecture.md) · [Comparison](docs/comparison.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md)

## License

[MIT](LICENSE)
