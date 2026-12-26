# Security Policy

## Supported Versions

| Version | Supported |
| ------- | --------- |
| 0.1.x (Linux amd64) | Yes |
| development snapshots / `:test` images | best effort |

## Reporting a Vulnerability

**Do not open a public issue for security problems.**

Use GitHub's private vulnerability reporting: open the
[Security tab](https://github.com/aaro-n/cloudflared-cache/security) and click
**Report a vulnerability**. If that option is unavailable, contact the
repository owner through their GitHub profile.

Please include:

- image tag / digest or commit of the affected build;
- the cache configuration with tokens and local file paths redacted;
- steps to reproduce and the observed impact.

You will receive an acknowledgement within 7 days and an assessment within 30
days. Fixes follow the normal release process; public disclosure is coordinated
with the fix.

## Scope

In scope: the cache engine (`cache/`), the cloudflared integration patches
(`patches/`), the build/release scripts (`scripts/`, `.github/`) in this
repository, and the published container images.

Out of scope: vulnerabilities in upstream
[cloudflared](https://github.com/cloudflare/cloudflared) itself (report those
to Cloudflare), your origin services, and general host/VPS hardening.

Design notes relevant to reports: the cache only stores explicitly configured
public static paths; requests carrying Authorization/Cookie/Signature headers,
Range requests and non-AE `Vary` responses are bypassed by design; log output
is redacted on every channel. Reports that any of these guarantees can be
bypassed are especially welcome.
