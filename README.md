# AGY Remote

A ToS-compliant, mobile-first remote PWA for Google Antigravity powered by the official **`agy acp`** (Agent Client Protocol, JSON-RPC 2.0) interface, **Go**, **PostgreSQL**, **Web Push (VAPID)**, and built-in **`mise`** global toolchain management.

## Features

- **100% ToS-compliant**: wraps unmodified official `agy acp`, `agy login --no-browser`, and `agy usage --json`.
- **Real-time streaming**: Markdown replies, collapsible Thinking traces, expandable Tool Call cards, and mid-turn cancel.
- **Full model controls**: dynamic per-session Model, Thinking Level (`low`/`medium`/`high`/`xhigh`), and Mode (`default`/`accept-edits`/`auto`/`plan`) pickers synced directly from `configOptions`.
- **Human-in-the-loop approvals**: high-contrast permission cards + urgent Web Push notifications with smart suppression (won't ping if you're already viewing that chat).
- **Reconnect catch-up**: monotonic `seq` event log in PostgreSQL + WebSocket `after_seq` replay survives iOS lock/background disconnects.
- **In-app Global Tools (`mise`) UI**: install/remove Go, Java, Node, Python, `uv`, Rust, etc., check outdated versions (with major/minor bump toggle), upgrade one or all, prune old versions, and stream live install logs — zero languages baked into the base Docker image.
- **Dual Tailscale modes**: `http` (behind a reverse proxy such as Caddy + Tailscale Serve, with optional `golink`) or `tsnet` (embedded Tailscale node with automatic Let's Encrypt TLS and `WhoIs` auth).
- **Extras**: full-text Postgres chat search, Git Diff viewer, `@file` autocomplete, `/` slash commands, image attachments, session fork, quota usage bars, and guided first-time `agy login --no-browser`.

## Integration with Tailscale Serve + Caddy (`http` mode)

1. Add `agy-remote` and `agy-postgres` from [`docker-compose.yml`](docker-compose.yml) to your stack (attach `agy-remote` to `agy-net` and `agy-internal`, and your Tailscale/proxy container to `agy-net`).
2. Add a reverse-proxy route in your `Caddyfile`:
   ```caddyfile
   :8087 {
     bind 127.0.0.1
     reverse_proxy agy-remote:8087
   }
   ```
3. Expose an HTTPS tailnet-only port (e.g. `7443`, `"AllowFunnel": false`) in Tailscale Serve proxying to `http://127.0.0.1:8087`.
4. *(Optional)* If you run `tailscale/golink`, uncomment the `golink.*` labels in `docker-compose.yml` to create a shortlink (e.g. `http://go/agy`).
5. On iOS Safari, tap **Share → Add to Home Screen** and set `VAPID_SUBJECT` (e.g. `mailto:you@example.com`) to enable Web Push.

## Embedded `tsnet` Mode

Set `TAILSCALE_MODE=tsnet`, `TS_HOSTNAME=agy`, `TS_AUTHKEY=tskey-auth-...`, and explicit public DNS (`9.9.9.10`, `1.1.1.1`) on the container. It joins your tailnet directly at `https://agy.<tailnet>.ts.net` with automatic HTTPS and `WhoIs` identity verification.

## Storage Layout

- `./data/agy-remote:/data` — small high-value state (`.gemini/`, `mise/config.toml`, `tsnet/`) suitable for backup.
- `agy-postgres-data` — PostgreSQL 19 named volume (native ext4 on OrbStack).
- `agy-workspaces` — isolated git repos named volume.
- `agy-tools` — `mise`-managed toolchains & build caches named volume (fast native ext4, kept out of backups).

## Local Development

```bash
cd web && npm install && npm run build && cd ..
export TAILSCALE_MODE=local
export DATABASE_URL="postgres://agy:secret@localhost:5432/agy_remote?sslmode=disable"
export WORKSPACES_DIR="$PWD/tmp-workspaces"
go run ./cmd/agy-remote
```

## Tests

```bash
cd web && npm run typecheck && npm run build && cd ..
go test -race ./...
go vet ./...
```
