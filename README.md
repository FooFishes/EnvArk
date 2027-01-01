<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/logo-dark.png">
  <img src="docs/images/logo.png" width="112" alt="EnvArk logo">
</picture>

# EnvArk

**Self-hosted secrets, certificates and lightweight KMS for developers and teams.**

Replace the `.env` files scattered across laptops, the certificates living in chat threads,
and the signing keys sitting on CI runners, with one server you run yourself.

[![License: AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-1d1d1f)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)](go.mod)
[![React](https://img.shields.io/badge/React-19-149ECA?logo=react&logoColor=white)](web/package.json)
[![PostgreSQL](https://img.shields.io/badge/PostgreSQL-18-4169E1?logo=postgresql&logoColor=white)](docker-compose.yml)
[![Status](https://img.shields.io/badge/status-pre--release-e8c468)](#status)

English&emsp;[简体中文](README.zh-CN.md)

<img src="docs/images/secrets.png" alt="The EnvArk console showing the secrets of a project environment" width="100%">

</div>

## Why EnvArk

Most teams start with `.env` files. Then a value leaks into Git, a teammate runs with a stale copy,
a certificate expires on a Friday night, and the release signing key ends up on every CI runner.
EnvArk keeps all of that in one place you control:

- **Every secret, one source of truth.** Projects, environments and folders, with history,
  rollback and cross-project references, so a shared API key is changed once.
- **Nothing to copy around.** `envark` hands secrets to your app as a managed `.env`,
  an interactive shell, or a one-off `envark run`, and keeps them in sync live.
- **Certificates that remind you.** Upload any certificate (web, mobile push, payment, mTLS),
  get parsed details and expiry reminders, or issue internal ones from your own private CA.
- **Signing without handing out keys.** CI sends a digest, EnvArk signs it with a key that never
  leaves the server, optionally behind an approval.
- **Built for audits.** Path-based permissions, approvals, temporary grants and a complete audit log.

## Features

<table>
<tr>
<td width="50%" valign="top">

### 🔑 Secrets
- Projects → environments → folders, compared side by side
- Single-line, multi-line and file values (up to 100 MiB)
- Full version history; roll back one key or a whole environment
- References like `${shared.prod.OPENAI_API_KEY}` that follow the source
- One-time share links, global search, import from `.env`

</td>
<td width="50%" valign="top">

### 💻 Local access
- `envark link`: a managed `.env` symlink, kept in sync by `envarkd`
- `envark activate`: a subshell with secrets in its environment
- `envark run -- <cmd>`: inject for one command, nothing on disk
- Docker Compose file secrets via `--secrets-dir`
- Credentials in the OS keychain; secret files on a RAM disk

</td>
</tr>
<tr>
<td valign="top">

### 📜 Certificates & private CA
- Host web, mobile, payment and client certificates with private keys
- Automatic parsing, chain checks and expiry reminders by email or webhook
- Format conversion: PEM, DER, PKCS #12, JKS
- Built-in root and intermediate CAs, issuance templates, CRLs
- `envark cert issue` with automatic renewal by `envarkd`

</td>
<td valign="top">

### ✍️ KMS & remote signing
- Signing (RSA, ECDSA) and encryption (AES-256-GCM) keys that are never exported
- `envark kms sign --file app.aab`: only the SHA-256 digest is sent
- Optional approval protection: a release signs only after someone approves
- Every signature is recorded in the audit log

</td>
</tr>
<tr>
<td valign="top">

### 🔄 Sync, rotation & gateway
- Push secrets to GitHub Actions, Jenkins and Cloudflare Workers; for GitHub, connect repositories through a GitHub App of your instance or enter an access token
- Automatic password rotation for PostgreSQL and Redis
- Short-lived dynamic database credentials
- Reach private networks through `envarkd --gateway`, no inbound ports

</td>
<td valign="top">

### 🛡️ Access control & audit
- Organizations, groups, built-in and custom roles, path policies
- Log in with a password, Passkey, email link or OIDC single sign-on, side by side; TOTP or Passkey as a second factor
- Machine identities: AppRole, or OIDC federation for CI (no stored secret)
- AI agents over remote MCP, limited to what you authorize and never shown a value
- Approvals, temporary grants (by time or single use), exportable audit log

</td>
</tr>
</table>

## Screenshots

<table>
<tr>
<td width="50%" valign="top"><img src="docs/images/certs.png" alt="Hosted certificates with expiry marks"><p align="center"><b>Certificates</b></p></td>
<td width="50%" valign="top"><img src="docs/images/kms.png" alt="KMS keys with approval protection"><p align="center"><b>KMS</b></p></td>
</tr>
<tr>
<td width="50%" valign="top"><img src="docs/images/sync.png" alt="Sync targets for GitHub Actions, Jenkins and Cloudflare"><p align="center"><b>Sync &amp; rotation</b></p></td>
<td width="50%" valign="top"><img src="docs/images/approvals.png" alt="Pending signing and secret change approvals"><p align="center"><b>Approvals</b></p></td>
</tr>
</table>

<details>
<summary>Audit log</summary>

<img src="docs/images/audit.png" alt="Audit log with filters and export">

</details>

## Quick start

You need Docker with Compose and Go 1.27 (only to generate the root key).

```sh
git clone https://github.com/FooFishes/EnvArk.git
cd EnvArk

# 1. Generate the root key. Keep it safe: it decrypts everything.
echo "ENVARK_MASTER_KEY=$(go run ./cmd/envark-server keygen)" > .env

# 2. Start PostgreSQL, Redis, the server and the console.
docker compose up --build
```

Open <http://localhost:8080>. The first visit walks you through creating the administrator
and printing the **recovery kit**, which restores the instance if the root key is ever lost.

> [!NOTE]
> The compose file serves plain HTTP on localhost. For anything beyond a local trial,
> put it behind HTTPS and set `ENVARK_PUBLIC_URL` (see [Configuration](#configuration)).

## Using the CLI

Install `envark` (and its short alias `eva`) and the `envarkd` daemon:

```sh
go install github.com/FooFishes/EnvArk/cmd/envark@latest
go install github.com/FooFishes/EnvArk/cmd/envarkd@latest
```

Sign in once, then bind a project directory:

```sh
envark login --server https://envark.example.com   # confirm in the browser
cd ~/code/payment-api
envark link -p payment-api -e dev                  # writes .envark.yaml (commit it) and a managed .env
```

Teammates who clone the repository run `envark link` once and get the same binding.
Other ways to use the same secrets:

```sh
envark activate staging          # a subshell with staging secrets; `exit` cleans up
envark run -e prod -- ./migrate  # inject for one command only
envark status                    # login, bindings and sync state
```

### In CI

GitHub Actions signs in with OIDC federation: add a trust rule for the repository in the console,
and there is no secret to store:

```yaml
permissions:
  id-token: write
steps:
  - run: envark run -p payment-api -e prod -- ./deploy.sh
    env:
      ENVARK_SERVER: https://envark.example.com
      ENVARK_ORG: acme
```

Elsewhere, use an AppRole (`ENVARK_CLIENT_ID` and `ENVARK_CLIENT_SECRET`), an access token
(`ENVARK_TOKEN`), or another platform's OIDC token (`ENVARK_OIDC_TOKEN` or `ENVARK_OIDC_TOKEN_FILE`).

Sign a release without the key leaving the server:

```sh
envark kms sign android-release --file app-release.aab -o app-release.sig
```

Messages follow the system language, English or Simplified Chinese; `ENVARK_LANG=en` or
`ENVARK_LANG=zh-CN` overrides it.

### From AI agents (MCP)

Claude, ChatGPT, Cursor and other agents work with EnvArk over remote MCP, from the cloud or any machine, without
a CLI login there. An instance administrator turns it on under *Instance settings → Agents*; then add
the address to the agent, for example in Claude Code:

```sh
claude mcp add --transport http envark https://envark.example.com/mcp
```

Each user authorizes their own agents in the browser, and picks every project or only some projects and environments,
and whether the agent may make changes. Agents see key names and history, never values: when a value is needed, the
agent hands you a link and you type it into EnvArk, or the server generates a random one. Anything else EnvArk does is
open to them too: deletions, rollbacks, approvals, permission changes and whatever involves a secret wait on a page
until you confirm, and secrets in the result are shown to you alone. Managing the organization is a separate
permission.

MCP needs `ENVARK_PUBLIC_URL`. If you run your own reverse proxy in front of `envark-server`, forward `/mcp`, `/oauth/`
and `/.well-known/oauth-*` as well as `/api/`. Claude on the web and ChatGPT connect from their vendors' servers, so they
need an address reachable from the internet.

### From Go

```go
c, err := envark.New("https://envark.example.com", envark.AppRole(clientID, secret))
if err != nil { /* ... */ }
defer c.Close(ctx)

url, err := c.Get(ctx, envark.Ref{Project: "payment-api", Environment: "prod"}, "DATABASE_URL")
```

The SDK lives in [`sdk/go`](sdk/go). Other languages call the REST API described in
[`api/openapi.json`](api/openapi.json).

## Architecture

<img src="docs/images/architecture.svg" alt="EnvArk architecture: clients talk to envark-server, which stores data in PostgreSQL and Redis; a gateway in a private network reaches databases through an outbound tunnel" width="100%">

| Component | Role |
| --- | --- |
| `envark-server` | Go REST API; stores everything encrypted in PostgreSQL; Redis holds sessions, rate limits and change notifications |
| Web console | Standalone React app in [`web/`](web), served by nginx in the Docker image |
| `envark` / `eva` | CLI for people and pipelines |
| `envarkd` | Local daemon: managed `.env` files, live sync, certificate renewal, and the network gateway |

### Security model

- **Envelope encryption in layers.** The root key wraps one master key per project (plus one per
  organization and a system key); project master keys wrap a separate data key for every version of
  every value. Rotating the root key re-wraps the master keys without re-encrypting any data.
- **Root key custody.** Keep the root key in the deployment (automatic unseal), or unseal by hand after
  each restart, with the whole key or with Shamir shares held by several administrators.
- **Recovery kit.** Printed once at setup; restores a snapshot on a fresh instance when the root key is gone.
- **Encrypted backups.** Scheduled snapshots, optionally encrypted to an age public key, pushed to local
  disk, S3, Cloudflare R2 or WebDAV, with retention.
- **Little left on client disks.** CLI credentials go to the OS keychain; `envarkd` keeps secret files
  on a RAM disk (Linux, macOS) or in an EFS-encrypted per-user folder wiped on lock (Windows).

## Configuration

The server reads its settings from environment variables:

| Variable | Default | Purpose |
| --- | --- | --- |
| `ENVARK_DATABASE_URL` | — | PostgreSQL connection URL |
| `ENVARK_REDIS_URL` | — | Redis connection URL (Redis 7 or later) |
| `ENVARK_MASTER_KEY` / `ENVARK_MASTER_KEY_FILE` | — | Root key, or a file holding it; leave both unset to unseal by hand |
| `ENVARK_PUBLIC_URL` | — | Address users open the console at; needed for links in notifications and invitation emails, SSO, Passkeys, login links, open registration, AI agents and the GitHub App |
| `ENVARK_HTTP_ADDR` | `:8080` | Listen address of the API |
| `ENVARK_COOKIE_SECURE` | `true` | Mark session cookies Secure; set `false` only for plain-HTTP trials |
| `ENVARK_TRUSTED_PROXIES` | — | CIDRs whose `X-Forwarded-For` is trusted |
| `ENVARK_SESSION_IDLE` / `ENVARK_SESSION_MAX_AGE` | `30m` / `24h` | Console sign-out after inactivity / at most |
| `ENVARK_MACHINE_TOKEN_TTL` | `1h` | Lifetime of machine identity access tokens |
| `ENVARK_GATEWAY_ADDR` / `ENVARK_GATEWAY_PUBLIC_ADDR` | — | Gateway port (TLS, forward at TCP level) and the address gateways dial |
| `ENVARK_WEBAUTHN_RP_ID` / `ENVARK_WEBAUTHN_ORIGINS` | from public URL | Passkey relying party overrides |
| `ENVARK_LOG_LEVEL` / `ENVARK_LOG_FORMAT` | `info` / `json` | Logging |

`envark-server` also has `migrate`, `keygen`, `openapi` and `version` commands.

## Development

```text
cmd/            envark-server, envark, eva, envarkd
internal/       server packages (secrets, pki, ca, kms, …); agent/ is the CLI and daemon
api/            OpenAPI contract generated from the server
web/            React 19 + TypeScript console (TanStack Router & Query, Base UI, MSW, Vitest)
sdk/go/         Go client library
deploy/         Dockerfiles and the nginx configuration of the console
.pair/          product rules: what each feature does, written for people
```

```sh
go test ./...        # integration tests also need ENVARK_TEST_DATABASE_URL, ENVARK_TEST_REDIS_URL
go generate ./api    # regenerate api/openapi.json after an API change

cd web
pnpm install
pnpm dev             # console on mock data, no server needed (alice / envark-demo)
pnpm dev:server      # console against a running server
pnpm test && pnpm lint
```

See [`web/README.md`](web/README.md) for the console, and [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request.

## Status

EnvArk is **pre-release**. All three planned phases are implemented: the core (secrets, identity,
local access, certificates, console), remote signing and external sync with a private CA, and
rotation, dynamic credentials, temporary grants and manual unsealing. The database schema may still
change without migrations until the first release; don't keep data you can't recreate yet.

Found a vulnerability? Please follow [SECURITY.md](SECURITY.md) rather than opening a public issue.

## License

EnvArk is licensed under the [GNU Affero General Public License v3.0](LICENSE).
If you run a modified version as a network service, you must offer its source to its users.
