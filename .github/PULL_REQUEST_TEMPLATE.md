## Summary

- What does this PR change and why?

## Verification Checklist

- [ ] `go vet ./...` and `go test -count=1 ./...` pass across modified Go modules (`go/`, `runner/`, `bridge/`, `desktop/`)
- [ ] `npm --prefix go/webui run build` and `node --test go/webui/tests/*.test.mjs` pass
- [ ] `node go/webui/tests/css-ratchet.mjs <base> HEAD` passes (`delta <= 0`) if CSS changed
- [ ] No real secrets, private hostnames, or third-party copyrighted assets introduced (`gitleaks` clean)
- [ ] User-facing copy matches [`docs/NAMING.md`](./docs/NAMING.md)
