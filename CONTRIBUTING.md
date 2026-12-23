# Contributing to Vazy

Thank you for contributing to **Vazy**, an open-source multi-account Personal Zalo & Official Zalo Bot AI assistant by **Muối**. Bug reports, security hardening, UX refinements, and well-tested Pull Requests are welcome.

All participants must uphold our [Code of Conduct](CODE_OF_CONDUCT.md).

## Workflow

1. Fork [`zonprox/vazy`](https://github.com/zonprox/vazy) and create a focused branch from `main` (e.g., `feat/scope-schedule` or `fix/ws-reconnect-guard`).
2. Follow [Conventional Commits](https://www.conventionalcommits.org/) (`feat:`, `fix:`, `docs:`, `refactor:`, `test:`, `chore:`).
3. Run the verification gates locally before opening a Pull Request:

```bash
# 1. Web frontend (build & sync embedded SPA before Go tests)
pnpm --dir web test:tokens
pnpm --dir web test:i18n
pnpm --dir web check
pnpm --dir web build
find internal/server/webdist -mindepth 1 ! -name '.gitkeep' -delete && cp -r web/dist/. internal/server/webdist/
node --test web/tests/zero-legacy-banlist.test.ts

# 2. Go backend
go test -race ./...
go vet ./...
golangci-lint run
gosec ./...
govulncheck ./...
CGO_ENABLED=0 go build ./...

# 3. Cloudflare & Docker
pnpm check:cf
docker compose config --quiet
```

4. Complete the Pull Request template with a concise summary, root cause, and verification evidence (attach Light/Dark screenshots for UI changes).

## Engineering Standards

- **Zero Legacy & Strict Modernity:** Go `1.27+` (`CGO_ENABLED=0`, `encoding/json/v2`, stdlib `uuid`, `testing/synctest`, `net/http.ServeMux`), React `19` + TypeScript `7` (`strict`, `erasableSyntaxOnly` — no `enum` or `namespace`), Tailwind CSS `v4`, `@base-ui/react`, `shadcn/ui` (`base-luma`), and Cloudflare `cf` (`cloudflare.config.ts` — never Wrangler).
- **Protocol Quarantine:** Keep all external Zalo wire compatibility quirks (`MD5`, `AES-CBC`, server payload quirks) isolated inside `internal/zalo/crypto` and `internal/zalo/wire`. Never call deprecated `/api/group/history` or auto-reconnect on `DuplicateConnection (3000)` / `KickConnection (3003)`.
- **English Codebase & Docs; Bilingual UI:** Write all source code, identifiers, comments, logs, commits, and `.md` files in concise English. Keep every user-facing Web UI string in both `web/src/i18n/en.ts` and `web/src/i18n/vi.ts` following [DESIGN.md](DESIGN.md).
- **Zero-Trust Security:** Never log or commit plaintext secrets, cookies, or tokens; preserve vault AAD binding, atomic `action_digest` approval consumption, SQLite `account_id` scoping, SSRF IP checks, and strict SHA-256 CSP + Trusted Types.

See [AGENTS.md](AGENTS.md), [DESIGN.md](DESIGN.md), [docs/architecture.md](docs/architecture.md), and [docs/protocol-spec.md](docs/protocol-spec.md) for full invariants.

## Out-of-Scope Contributions (Anti-Abuse Policy)

Vazy is built for legitimate personal and business productivity with human-in-the-loop oversight. We **do not accept** features designed for bulk spam, unsolicited mass messaging, account farming, or bypassing platform safety controls.

## License & Clean-Room Originality

All contributions must be your original work or compatible with **`AGPL-3.0-only`**. Do not submit copied proprietary third-party code, leaked credentials, or unlicensed assets. By submitting a contribution, you agree that it is licensed under the **GNU Affero General Public License v3.0 (`AGPL-3.0-only`)** ([LICENSE](LICENSE)) and respects [TRADEMARK.md](TRADEMARK.md).
