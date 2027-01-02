# Contributing to Nisoo

Thank you for your interest in contributing to **Nisoo**!

## Development Architecture & Constraints

- **Pure Go Core (`0 CGO`)**: The core runtime (`go/`), shared native runner (`runner/`), and optional remote bridge (`bridge/`) must remain `CGO_ENABLED=0` cross-compilable for `linux/amd64`, `linux/arm64`, `windows/amd64`, and `darwin/*`.
- **Single Shared React UI**: Desktop (`desktop-tauri/`, Rust + Tauri 2 — sole desktop shell), Android (Capacitor), and self-hosted Web share the exact same React 19 + TypeScript + Vite 8 bundle in `go/webui/`.
- **Strict CSS Ratchet**: New WebUI styles must use semantic theme tokens (`var(--...)`) rather than raw hex/rgb literals, `!important`, or new `backdrop-filter` rules. Every PR is gated by:
  ```bash
  node go/webui/tests/css-ratchet.mjs <base-sha> HEAD
  ```
- **Zero-Secret Policy**: Never commit API keys, personal environment files, SQLite databases, or real hostnames/IPs. Run `gitleaks` before opening a PR.
- **License Separation**: Code contributions are accepted under **Apache-2.0** (`LICENSE`). Official brand marks and built-in character ensemble assets are governed separately by `CONTENT_LICENSE.md`. Do not submit third-party copyrighted characters or unauthorized voice clones.

## Local Setup & Verification

Prerequisites: Go `1.26+`, Node.js `24+`, Python `3.12+`.

```bash
# 1. Build WebUI & run contract tests
cd go/webui && npm ci && npm run build && node --test tests/*.test.mjs

# 2. Verify Go modules & Tauri 2 Rust desktop shell
cd ../../runner && go vet ./... && go test -race -count=1 ./...
cd ../bridge && go vet ./... && go test -race -count=1 ./...
cd ../go && go vet ./... && go test -count=1 ./...
cd ../desktop-tauri/src-tauri && cargo fmt --check && cargo clippy --all-targets -- -D warnings && cargo test

# 3. Verify Python helpers & optional sidecar auth
cd .. && python scripts/test-pro-sync.py && python scripts/test-deploy.py
cd patch-sidecar && python -B -m unittest -v test_server
```

## Pull Request Checklist

1. Keep `VERSION` and version guards passing (`go test -run TestVersionSingleSourceOfTruth ./go`).
2. Add or update unit/contract tests for every behavior change.
3. Verify the CSS ratchet delta is `<= 0` when touching CSS under `go/webui/src/`.
4. Keep user-facing terminology and architectural boundaries aligned with [`docs/BOUNDARIES.md`](./docs/BOUNDARIES.md) and [`docs/NAMING.md`](./docs/NAMING.md).
