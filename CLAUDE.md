# CLAUDE.md

@AGENTS.md

## Quick Reference

- **Docs hub**: [docs/README.md](docs/README.md) (architecture, security, retention, restore & verification, CLI reference, development).
- **Historical plans**: [docs/archive/README.md](docs/archive/README.md) (do not treat archived plans as active specs).
- **Before finishing edits**:
  - Backend changes: `go vet ./... && go test -count=1 ./...` (add `-tags webkit2_41 -race` on Linux).
  - IPC/DTO changes (`app.go`, `internal/models/types.go`): run `wails generate module` before frontend checks.
  - Frontend changes: `cd frontend && npx oxlint && npx oxfmt --check src && npx knip && npx tsc --noEmit && npm run build`.
- **Git discipline**: Commit cleanly with explicit file staging; never push or tag unless explicitly asked.
