# Contributing to EnvArk

Thanks for your interest in EnvArk. Issues and pull requests are welcome, in English or Chinese.

## Before you start

- For anything larger than a small fix, open an issue first so we can agree on the behavior.
- Security problems go through [SECURITY.md](SECURITY.md), never a public issue.
- EnvArk is pre-release: the database schema may change without migrations until the first release.

## Product rules

The `.pair/` directory describes what every feature does, block by block, in plain language
(currently in Chinese). It is the reference for expected behavior:

- Read the rules for the area you change before changing it.
- When your change alters user-visible behavior, update the matching rule in the same pull request.

## Setting up

Requirements: Go 1.27, Node.js 22.18 or later with pnpm, Docker (for PostgreSQL and Redis).

```sh
# Server and CLI
go build ./...
go test ./...

# Integration tests need a disposable PostgreSQL database and Redis index; they wipe them.
export ENVARK_TEST_DATABASE_URL='postgres://envark:envark@127.0.0.1:5432/envark_test?sslmode=disable'
export ENVARK_TEST_REDIS_URL='redis://127.0.0.1:6379/15'
go test -p 1 ./...

# Web console
cd web
pnpm install
pnpm dev          # runs on mock data, no server needed
pnpm test
pnpm lint
```

After changing the API, regenerate the contract with `go generate ./api` and commit `api/openapi.json`;
the console regenerates its client from it (`pnpm gen:api`).

## Pull requests

- Keep each pull request focused on one change, with tests for the behavior it adds or fixes.
- Go code is formatted with `gofmt`; the console with Biome (`pnpm format`).
- Commit messages start with a type (`feat:`, `fix:`, `docs:`, `test:`, `refactor:`) and describe
  what users notice, not how the code does it.
- Make sure `go test ./...`, `pnpm test`, `pnpm typecheck` and `pnpm lint` pass.

By contributing, you agree that your contributions are licensed under the
[GNU Affero General Public License v3.0](LICENSE).
