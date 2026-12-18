# Runbook

## Quick Start

### Prerequisites

- Go matching `go.mod` (`go version`)
- golangci-lint v2 (`golangci-lint --version`)
- lefthook (`lefthook --version`) — pre-commit hooks
- Docker with Compose on k-server (deployment only)

### Setup

```bash
git clone https://github.com/kadragon/apis-data-spcdeinfoservice-cloud-run
cd apis-data-spcdeinfoservice-cloud-run
lefthook install                # install pre-commit hooks

# set required env vars
export AUTH_API_KEY="your-key"
export DATAGOKR_SERVICEKEY="your-servicekey"

go run ./cmd/server             # starts on :3000
```

### Verify

```bash
curl http://localhost:3000/health          # expect: 200 OK
curl -H "x-api-key: $AUTH_API_KEY" http://localhost:3000/SpcdeInfoService/getAnniversaryInfo
```

## Build

| Command | Purpose |
|---------|---------|
| `go build ./...` | Compile check |
| `go run ./cmd/server` | Run locally (PORT=3000) |
| `PORT=8080 go run ./cmd/server` | Run on specific port |

## Test

| Command | Purpose |
|---------|---------|
| `go test ./... -race` | Full test suite with race detector |
| `go test ./internal/proxy/... -race -v` | Proxy tests verbose |
| `go test ./internal/services/... -race -v` | Service registry tests verbose |

Test files: `*_test.go` alongside source. No external test DB needed — all tests are unit tests with httptest.

## Lint & Format

| Command | Purpose |
|---------|---------|
| `golangci-lint run ./...` | Full lint check |
| `goimports -w .` | Format + organize imports |
| `gofumpt -w .` | Strict Go formatting |

Pre-commit hook (lefthook) runs lint + test + build automatically on `git commit`.

## Production on k-server

Run all deployment commands from `~/services/opendata-proxy`. The checkout is
`src/`. Install the tracked Compose file **one level above the checkout** so
`build: ./src` resolves correctly. The proxy listens on port 8080 inside the
Compose network with no published host port. The remotely managed Cloudflare
Tunnel `opendata-proxy` routes `https://opendata-proxy.kadragon.work` to
`http://opendata-proxy:8080`. Both festival-cf and bid-lens send `x-api-key`.

Keep the same project directory and default project name `opendata-proxy`
so Compose reuses `opendata-proxy_default`. Do not start a second project
from `src/` or override the project name.

Both containers run with a read-only root filesystem, all capabilities
dropped and privilege escalation disabled. Each has a 256 MiB memory cap
and 128 PID limit. The proxy uses a 192 MiB Go soft memory limit. Check
`docker stats --no-stream` and container restart counts after a rollout.

### First installation only

On a fresh host with Docker Compose and Git, prepare the following layout.
Skip this step on an existing installation to preserve its credentials.

```bash
mkdir -p ~/services/opendata-proxy
cd ~/services/opendata-proxy
git clone https://github.com/kadragon/apis-data-spcdeinfoservice-cloud-run.git src
cp src/docker-compose.yaml .
install -m 600 src/proxy.env.example proxy.env
install -m 600 src/tunnel.env.example tunnel.env
```

Fill in the files privately before starting. Keep both outside Git at mode
`600`. Avoid printing resolved Compose configuration or container environments.

| File | Values |
|---|---|
| `proxy.env` | `AUTH_API_KEY` shared with the Workers, decoded `DATAGOKR_SERVICEKEY` for data.go.kr, `PORT=8080` |
| `tunnel.env` | `TUNNEL_TOKEN` for the remotely managed tunnel |

Optional caching starts only with `CACHE_ENABLED=true` in `proxy.env`.
`CACHE_TTL_MINUTES` defaults to 10. A data.go.kr error carried in HTTP 200
can remain cached for that interval. Only responses with a known length up to
512 KiB are eligible. The in-memory cache stops accepting new keys at 64 entries
until space becomes available.

### Redeploy after merge

Confirm a clean checkout on `main` and record the currently deployed commit
for rollback. A merge alone does not deploy.

```bash
cd ~/services/opendata-proxy
git -C src status --short --branch
git -C src rev-parse HEAD
git -C src pull --ff-only && docker compose up -d --build
```

When the release changes Compose, split the last command after the pull.
Compare `diff -u docker-compose.yaml src/docker-compose.yaml`, keep a copy
of the previous manifest outside `src/`, and apply reviewed changes before
running `docker compose config --quiet && docker compose up -d --build`.
For first installation, run just the validation and startup commands.

### Upgrade the tunnel connector

The manifest pins `cloudflare/cloudflared:2026.12.2`. To upgrade, review
the release notes, change the tag in the tracked manifest through a PR,
then apply the merged manifest in the project directory as described above.
Run `docker compose pull cloudflared` followed by
`docker compose up -d --no-deps cloudflared` and verify connectivity.
To revert, restore the previous manifest and rerun those two commands.

### Check health and logs

```bash
docker compose ps
docker logs opendata-proxy --tail 100
docker logs opendata-proxy-tunnel --tail 100
curl -fsS --max-time 10 https://opendata-proxy.kadragon.work/health
```

Expect HTTP 200 and `{"status":"ok"}`. This verifies the tunnel and proxy.
Check an authenticated request from each Worker separately, including the
data.go.kr result code.

- **Startup failure** — Check required variable names, nonempty values,
  file ownership and permissions. The proxy image has no shell.
- **Tunnel unavailable or 502 without proxy logs** — Check the connector
  logs, token, shared network and remote origin URL. A host-side request
  to localhost:8080 cannot reach the unpublished port.
- **401 or 404** — Check the Worker key and the [allowed routes](../README.md#proxy-routes).
- **413, 414 or 429** — Send a bodyless request, keep the URI within 8 KiB
  and reduce concurrency. The two Workers share 32 slots. There is no per-IP
  rate policy. A partial response can end abruptly on an upstream timeout.
- **Upstream errors** — Inspect JSON WARN/ERROR events and attempt counts.
  Dial and TLS each have a 3-second limit within a 10-second attempt including
  body reads. One retry after 1 second gives a 21-second upstream budget.
  Upstream 4xx responses are never retried. Check DNS and outbound HTTPS
  from k-server for connection failures.

### Rotate credentials

Edit only the relevant file, preserve mode `600`, and recreate the affected
service so it reads the new environment. Coordinate `AUTH_API_KEY` with both
Workers in a maintenance window because the proxy accepts one key at a time.
For `DATAGOKR_SERVICEKEY`, confirm the replacement covers the required APIs.
For a tunnel rotation, obtain the new token for the existing tunnel and update
`tunnel.env`. Run the matching command, then repeat the checks above and retire
the old credential where applicable.

```bash
docker compose up -d --no-deps --force-recreate opendata-proxy  # proxy.env
docker compose up -d --no-deps --force-recreate cloudflared     # tunnel.env
```

### Roll back

Confirm the checkout is clean. Restore the saved manifest if it changed.
Keep the current credentials. Substitute the recorded known-good SHA below.

```bash
git -C src switch --detach KNOWN_GOOD_SHA && docker compose up -d --build
```

Repeat the health and Worker checks. Leave the checkout detached until a fix
has merged, then run `git -C src switch main` before the next redeploy.
