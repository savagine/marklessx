# Contributing

You need Go 1.24 or later and nothing else.

```sh
make test    # everything
make lint    # gofmt and vet
make fuzz    # fuzzing, a few minutes
make docs    # after changing rules or formats
```

- **No dependencies.** The module uses only the standard library, which keeps cross-compiling trivial and the supply chain empty.
- **No re-encoding.** A change that alters decoded pixels, frames or samples will not be accepted. Neither will attacks on watermarks embedded in content.
- **Prove it.** New behaviour needs a test. For a format, add a fixture as described in [architecture](docs/architecture.md#adding-a-format).
- Do not add files from other projects unless their license allows it, and never real photos with personal data.
- Interface text needs English and Spanish.

To report a file that is handled wrongly, open an issue with the output of `marklessx inspect --json`. Remove private details first, and attach the file only if you can share it publicly.
