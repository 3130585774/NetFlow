# Repository Guidelines

## Project Structure & Module Organization

NetFlow is a Go module (`github.com/3130585774/netflow`) for an intranet tunneling system with three runtime roles. Command entrypoints live in `cmd/center`, `cmd/node`, and `cmd/client`. Shared Go code lives under `pkg/`: `acl`, `cache`, `config`, `i18n`, `logx`, `metrics`, `nodeagent`, `payment`, `proto`, `ratelimit`, `relay`, `store`, `transport`, and `tunnelproto`. Center persistence uses PostgreSQL through `pkg/store`. The center web console is a React/Vite app in `web/`, with source in `web/src` and production assets generated to `web/dist`. Tests are colocated with packages as `*_test.go`. Historical code is kept in `legacy_snapshot/2026-05-02/`; treat it as reference material, not active source.

## Build, Test, and Development Commands

- `go test ./...`: run all unit tests.
- `npm --prefix web install`: install React/Vite frontend dependencies.
- `npm --prefix web run dev`: start the frontend dev server; `/api` and `/v1` proxy to `127.0.0.1:18000`.
- `npm --prefix web run build`: build the center customer/admin web console into `web/dist`.
- `make package`: build web assets and package center/node/client for Linux, Windows, and macOS.
- `go test ./pkg/proto ./pkg/acl ./pkg/nodeagent ./pkg/transport/...`: run the main package test set during focused iteration.
- `go run ./cmd/center`: start the center API and React web console. It reads `config.yaml` by default; use `--config /path/to/config.yaml` for another file.
- `go run ./cmd/node`: start a node tunnel entrypoint from the `node` section in `config.yaml`.
- `go run ./cmd/client --center http://127.0.0.1:18000 --lang auto`: open the Bubble Tea client TUI with system-language i18n.
- `go run ./cmd/client --mode register --center http://127.0.0.1:18000 --username alice --password secret`: self-register a customer account.
- `go run ./cmd/client --mode redeem --center http://127.0.0.1:18000 --username alice --password secret --card CODE`: redeem a one-time card into the logged-in account.
- `go run ./cmd/client --mode create --center http://127.0.0.1:18000 --username admin --password admin --client-id c1 --protocol tcp --target 127.0.0.1:8080 --external-port 0`: create a TCP tunnel and keep the client relay running. Use `--protocol udp` for UDP targets.
- `go build ./cmd/...`: compile all command binaries.

## Coding Style & Naming Conventions

Use standard Go formatting: run `gofmt` on changed `.go` files before committing. Keep package names short, lowercase, and domain-specific (`proto`, `registry`, `nodeagent`). React components in `web/src` use PascalCase, hooks/state helpers use camelCase, and CSS class names use kebab-case. Prefer explicit validation errors and small helpers over broad abstractions.

## Testing Guidelines

Use Go’s built-in `testing` package. Place tests next to the code they exercise and name them `TestXxx`, as in `memory_test.go` and `validate_test.go`. Add table-driven tests for validation rules and registry behavior. Run `go test ./...` and `npm --prefix web run build` before opening a pull request.

## Commit & Pull Request Guidelines

Recent history uses short, direct commit subjects, including conventional prefixes such as `feat:` and brief Chinese summaries. Prefer imperative subjects under 72 characters, for example `feat: add tcp transport health checks` or `fix: reject invalid tunnel protocol`.

Pull requests should describe the changed behavior, list test commands run, and note configuration or CLI changes. Link related issues when available. For runtime changes, include example commands or logs.

## Security & Configuration Tips

Do not commit real admin tokens, host credentials, or production node addresses. Keep defaults safe for local development, and document new environment variables or flags in `README.md` when adding configuration.
