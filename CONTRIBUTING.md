# Contributing to BANKSAL

BANKSAL is a public open-source project (Go backend, Svelte 5 + Vite web
console). Contributions are welcome via pull requests against `main`.

## Ground rules

- **Documentation and code comments are in English.** Branch names, commit
  messages, pull request titles/descriptions, and code comments use a neutral,
  objective engineering tone. Do not reference private chats or conversations.
- **Never commit secrets.** No `.env` files, API keys, bearer tokens,
  `BANKSAL_ENCRYPTION_KEY`, R2 credentials, TLS private keys, or SQLite
  database files. Only `.env.example` templates may be tracked.
- **Respect the isolation invariants** described in [`AGENTS.md`](AGENTS.md),
  in particular: the external addon listener (`:8081`) serves the Global
  catalog only, and Personal Vault tracks must never be exposed through it.
- **Do not bump version tags or release metadata** unless a maintainer
  explicitly asks for it.

## Branch naming

Create a focused branch from `main` with a short, natural, lowercase
hyphenated English name describing the change directly, for example
`fix-cover-audio` or `stream-worker-csp`.

Do not use template prefixes with slashes such as `feat/`, `fix/`, `chore/`,
`docs/`, or `improve/`.

## Commit messages

Write short, technical, natural English messages describing what changed, for
example `Strip inline word timings when normalizing lyrics` or
`Enforce addon Global catalog isolation`.

Do not use template prefixes such as `feat:`, `fix:`, `improve:`, `chore:`, or
`docs:`.

Keep code comments minimal: only for important or non-obvious logic
(invariants, security boundaries, edge cases), never restating the code.

## Verification

Run these before pushing and opening a pull request against `main`:

```bash
gofmt -l internal/ cmd/   # must print nothing
go vet ./...
go test -race ./...
go build ./...
```

If `frontend/` is modified, also run:

```bash
cd frontend
npm run check
npm test
npm run build
```

Add or update focused unit/integration tests for any new API route, SQL query,
quota rule, or bug fix. When touching library queries, search, statistics, or
addon handlers, verify tenant/Vault isolation explicitly. Do not bypass or
disable failing tests, race checks, or security checks.

If you add or change an HTTP route in `internal/console/server.go`, update
[`docs/openapi.yaml`](docs/openapi.yaml) in the same pull request, and record
operator-visible changes under `[Unreleased]` in
[`CHANGELOG.md`](CHANGELOG.md).

## Pull requests

- Target `main`; keep each pull request scoped to one change.
- Describe what changed, why, and how it was verified (commands run and their
  results).
- Note any `.env` variable, schema migration, or deployment step an operator
  must apply when upgrading.
