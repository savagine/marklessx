# Security

Report vulnerabilities privately through [GitHub security advisories](https://github.com/savagine/marklessx/security/advisories/new). Please do not open a public issue.

Useful reports include crashes, or excessive time or memory with crafted files, private data that survives while the report says "verified", files damaged by cleaning, and ways around the server's access checks or the MCP `--root` limit.

Only the latest release receives fixes. Release files come with `SHA256SUMS` and build attestations:

```sh
gh attestation verify marklessx_linux_amd64.tar.gz --repo savagine/marklessx
```
