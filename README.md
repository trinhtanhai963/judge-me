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

## Development & Tests

```bash
# Backend (Go)
cd backend && go test -race ./... && go vet ./...

# Frontend (Nuxt)
cd frontend && npm run check && npm run typecheck

# Judge (Rust)
cd judge && cargo test --locked
```
