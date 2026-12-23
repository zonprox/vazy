## Summary

<!-- Describe what this PR changes and why. Link related issues using `Closes #123`. -->

## Type of Change

- [ ] Bug fix (non-breaking change fixing an issue)
- [ ] New feature (non-breaking change adding functionality)
- [ ] Security hardening
- [ ] Refactoring / cleanup
- [ ] Documentation / CI / deployment update

## Verification

- [ ] Go backend: `go test -race ./...`, `go vet ./...`, `golangci-lint run`, `gosec ./...`, `govulncheck ./...`, `go build ./...`
- [ ] Web frontend: `pnpm --dir web test:tokens`, `pnpm --dir web test:i18n`, `node --test web/tests/zero-legacy-banlist.test.ts`, `pnpm --dir web check`, `pnpm --dir web build`
- [ ] Cloudflare & Docker: `pnpm check:cf` and `docker compose config --quiet` (if applicable)
- [ ] Verified UI changes in Light & Dark modes and both `en` and `vi` locales (if applicable)

## Architecture & Security Checklist

- [ ] Zero legacy patterns (Go 1.27 `encoding/json/v2` + stdlib `uuid`, React 19, `@base-ui/react`, `cf` config — no Wrangler)
- [ ] External Zalo wire quirks stay quarantined in `internal/zalo/crypto` and `internal/zalo/wire`
- [ ] Preserves vault AAD binding, atomic `action_digest` approvals, SQLite `account_id` isolation, SSRF checks, and SHA-256 CSP + Trusted Types
- [ ] All source code, comments, logs, and `.md` docs are in English; user-facing UI strings are bilingual via `web/src/i18n/`
- [ ] No secrets, cookies, tokens, or personal data included in code, logs, or screenshots
- [ ] Complies with Vazy's anti-abuse policy and `AGPL-3.0-only` license

## Screenshots (if UI change)

<!-- Attach before/after screenshots in Light and Dark themes for visual changes. -->
