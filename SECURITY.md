# Security Policy

## Reporting a Vulnerability

If you discover a security vulnerability in **Nisoo** (credential leakage, SSRF bypass, auth/CSRF issue, sandbox escape, or unauthorized execution in Core, Desktop, Android, Bridge, or Sidecars), **please do NOT open a public GitHub issue**.

Instead, report it privately using one of the following channels:

1. **GitHub Security Advisories**: Open a private advisory under the repository's **Security → Advisories → Report a vulnerability** tab.
2. **Direct Maintainer Contact**: Reach out to `@ohlao` via the official repository contact link with:
   - Affected component & version (`GET /healthz` `version` and `schemaVersion`)
   - Minimal reproduction steps or proof-of-concept
   - Estimated impact and any suggested remediation

We aim to acknowledge reports within **48 hours** and provide a coordinated patch window before public disclosure.

## Supported Versions

| Version | Supported |
| --- | --- |
| `2026.x` (CalVer) | Yes (current) |
| `1.4.x` | Security fixes only |
| `< 1.4.0` | No — please upgrade |

## Security Architecture Highlights

- **Credential Isolation**: API keys and tokens are stored only in environment variables or `managed-credentials.env` (never in SQLite or export packs). Desktop cloud tokens use OS-level Windows DPAPI encryption (`dpapi:v1:`).
- **Fail-Closed Execution & Approvals**: Core is the single approval authority (`POST /api/v1/approvals/decide`); expired or conflicting approvals fail closed (`409`). Bridge and Patch Sidecar refuse to serve without non-empty secrets.
- **Android Release Hardening**: Release builds disable cleartext HTTP (`usesCleartextTraffic="false"`), block mixed content, restrict WebView navigation, and are verified post-build via `mobile/verify-release.py`.
- **Container Hardening**: Production Compose templates enforce read-only root filesystems, `cap_drop: ALL`, `no-new-privileges:true`, and loopback-only default bindings.
