# Usage

`marklessx <command> --help` lists every option. Options can go before or after the paths. Messages are in English or Spanish, depending on `LANG`; force one with `--lang=en` or `MARKLESSX_LANG=en`.

## Commands

| Command | Purpose |
| --- | --- |
| `inspect` | Show the marks in files, folders or standard input. `marklessx file` is a shortcut |
| `clean` | Remove them. Writes `name.clean.ext` next to the original unless you use `-o` or `-i` |
| `check` | Like `inspect`, but prints only files with marks and exits with 1 when it finds any |
| `verify` | Show C2PA manifests and check their signatures and hashes |
| `compare` | Prove that two PNG, JPEG or GIF images have identical pixels |
| `watch` | Clean files as they appear in a folder |
| `serve` | Web page and [HTTP API](api.md) |
| `mcp` | Server for AI assistants |
| `hook` | Install, remove or run the Git pre-commit hook |
| `formats`, `rules`, `completion`, `version` | Reference |

Folders are searched recursively. Links inside them are not followed, and `.git`, `node_modules` and similar folders are skipped.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Success |
| 1 | Marks found (`check`, `--fail-on`, `hook run`), marks left after cleaning, images differ, or invalid C2PA |
| 2 | Wrong usage, or a file could not be processed |

## What to keep

By default MarklessX keeps what changes how a file looks: orientation, colour profiles, fonts, reviewer names on comments.

- `--keep c2pa,icc,orientation,tags` leaves those alone. `tags` means titles, artists, albums and cover art.
- `--strict` also removes colour profiles, reviewer names, Word editing-session numbers, annotation dates and private-use characters.
- `--typography` turns smart quotes, long dashes and ellipses into ASCII. It is off by default because those characters are ordinary writing, not a sign of AI.
- `--disclose ai` (or `composite`) writes a minimal IPTC digital source type into clean JPEG, PNG and WebP images.

## File names

A name can give away as much as the metadata: `ChatGPT Image Dec 28.png` or `IMG_20261228_101500.jpg`. `inspect` points these out. `clean --rename` writes the copies as `file-3f9a…` with the same extension.

Two inputs that would end up in the same output file are an error, so nothing is overwritten by accident.

## Verified, or not

A copy is called verified when MarklessX could read all of it and found nothing left to remove. If the file is damaged, or holds a part that MarklessX does not understand, that part is copied as it is, the report has `"incomplete": true`, and the copy is not called verified.

## In place

`clean -i` writes a temporary file in the same folder and renames it over the original only after the result passes a second inspection. `--backup .orig` keeps the original too.

## Configuration

The nearest `.marklessx.json`, from the current folder upwards, sets defaults:

```json
{
  "exclude": ["testdata", "**/*.golden"],
  "ignore": ["meta.software"],
  "keep": ["icc"],
  "strict": false,
  "deep": false,
  "typography": false,
  "fail_on": "medium"
}
```

`ignore` takes [rule names](rules.md). Unknown settings are errors, so a typo cannot silently disable a check.

## Output formats

`--format` accepts `human`, `json`, `jsonl`, `sarif`, `markdown` and `github`. Text that comes from files has its control characters removed before it is printed.

## Continuous integration

GitHub Actions, with results in the code scanning tab:

```yaml
permissions:
  contents: read
  security-events: write
steps:
  - uses: actions/checkout@v7
  - uses: savagine/marklessx@v0.1.0
    with:
      paths: .
      sarif: marklessx.sarif
  - uses: github/codeql-action/upload-sarif@v4
    if: always()
    with:
      sarif_file: marklessx.sarif
```

Inputs: `paths` and `args` (one per line), `fail-on` (`info`, `low`, `medium`, `high` or `never`), `sarif`, `version`.

Any other system:

```sh
curl -fsSL https://raw.githubusercontent.com/savagine/marklessx/main/scripts/install.sh | sh
~/.local/bin/marklessx check --fail-on high .
```

## pre-commit

`marklessx hook install` adds a hook that checks the staged version of each file. With the pre-commit framework:

```yaml
repos:
  - repo: https://github.com/savagine/marklessx
    rev: v0.1.0
    hooks:
      - id: marklessx        # block
      # - id: marklessx-clean  # or clean in place
```

## MCP

```json
{ "mcpServers": { "marklessx": { "command": "marklessx", "args": ["mcp", "--root", "/path/to/allow"] } } }
```

Tools: `inspect_file`, `clean_file`, `inspect_text`, `clean_text`, `verify_provenance`. `clean_file` never overwrites. `--root` limits which files can be reached. `inspect_text` is useful to screen untrusted text for instructions hidden in invisible characters.

## Shell completion

```sh
marklessx completion bash > ~/.local/share/bash-completion/completions/marklessx
marklessx completion zsh > "${fpath[1]}/_marklessx"
marklessx completion fish > ~/.config/fish/completions/marklessx.fish
```
