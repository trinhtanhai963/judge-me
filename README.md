# judge-me

Online Judge platform built with **Go**, **Nuxt 4**, **PostgreSQL**, **Redis**, **RabbitMQ**, and a **multi-worker Rust Judge** powered by `ioi/isolate` (cgroups v2).

## Repository Layout

- `backend/` — Go REST API, WebSocket hub, TCP judge bridge, migrations, and async workers.
- `frontend/` — Nuxt 4 web UI (public site + Admin Console).
- `judge/` — Multi-worker Rust judge daemon with `isolate` sandbox support.
- `deploy/` — Reverse proxy configuration (`nginx.conf`).
- `docker-compose.prod.yaml` — Production Docker Compose stack.
- `docker-compose.yaml` — Local development infrastructure (`postgres`, `redis`, `rabbitmq`).

## Production Quickstart

1. Copy `.env.prod.example` to `.env` and fill in real secrets and domain settings:
   - `DB_PASSWORD`, `RABBITMQ_PASS`, `JWT_SECRET` (32+ random characters)
   - `SITE_URL`, `HTTP_CORS_ORIGINS`, `SESSION_COOKIE_SECURE=true` (behind HTTPS)
   - `JUDGE_ID`, `JUDGE_KEY`, `JUDGE_WORKERS` (and optional CPU pinning)
   - Optional: `WEBAUTHN_*` (required for Passkey login) and `OAUTH_*`
2. Start the stack:
   ```bash
   docker compose -f docker-compose.prod.yaml --profile rust-judge up -d
   ```
3. Visit `/setup` to create the initial superuser account.
4. Register matching judge entries in `/admin/judges` (e.g. `hgoj-1`..`hgoj-4` for `JUDGE_ID=hgoj`, `JUDGE_WORKERS=4`).
5. Verify:
   ```bash
   curl -sf http://localhost/health
   curl -sf http://localhost/api/v1/judges
   ```

## Deploy with Dockge (GHCR)

`compose.dockge.yaml` is self-contained (inline `nginx.conf`, named `problems` volume, no `judge.yml` file required):

1. Wait for the **Publish Docker Images (GHCR)** GitHub Actions workflow to push `judge-me-api`, `judge-me-frontend`, and `judge-me-judge`.
2. Either set the 3 packages to **Public** under GitHub → **Packages**, or run `docker login ghcr.io` once on the server with a PAT (`read:packages`).
3. Paste `compose.dockge.yaml` and your `.env` (based on `.env.dockge.example`) into Dockge, then click **Deploy**.

## Development & Tests

```bash
# Backend (Go)
cd backend && go test -race ./... && go vet ./...

# Frontend (Nuxt)
cd frontend && npm run check && npm run typecheck

# Judge (Rust)
cd judge && cargo test --locked
```
