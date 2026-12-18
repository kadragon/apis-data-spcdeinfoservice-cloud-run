# opendata-proxy

Server-to-server proxy for Korean cultural events and public procurement APIs ([data.go.kr](https://data.go.kr)).
It authenticates callers with `x-api-key` and injects the upstream service key.
Production runs on k-server behind a Cloudflare Tunnel at
`https://opendata-proxy.kadragon.work`. See the [runbook](docs/runbook.md).

## Proxy Routes

Use a bodyless GET with a request URI of at most 8 KiB. Browser CORS is disabled.
The direct route forwards operations under `https://apis.data.go.kr/B553457/cultureinfo/`.

```bash
curl -H "x-api-key: YOUR_API_KEY" \
  "http://localhost:3000/B553457/cultureinfo/detail2?seq=384565"
```

**Procurement aliases**

| Route | Upstream path |
|---|---|
| `/BidPublicInfoService/getBidPblancListInfoServc` | `/1230000/ad/BidPublicInfoService/getBidPblancListInfoServc` |
| `/PubDataOpnStdService/getDataSetOpnStdBidPblancInfo` | `/1230000/ao/PubDataOpnStdService/getDataSetOpnStdBidPblancInfo` |

## Environment Variables

| Variable | Required | Description |
|---|---|---|
| `AUTH_API_KEY` | Yes | Client authentication key, checked via `x-api-key` header |
| `DATAGOKR_SERVICEKEY` | Yes | Service key injected into proxied requests to data.go.kr |
| `PORT` | No | Server port (default: 3000, Dockerfile sets 8080) |

## Commands

```bash
go build ./...        # Build
go run ./cmd/server   # Run locally
go test ./...         # Test
golangci-lint run     # Lint
```

## Usage

All requests require an `x-api-key` header matching `AUTH_API_KEY`. `/health` is public.

```bash
curl -H "x-api-key: YOUR_API_KEY" \
  "http://localhost:3000/PubDataOpnStdService/getDataSetOpnStdBidPblancInfo?numOfRows=10&pageNo=1"

curl -H "x-api-key: YOUR_API_KEY" \
  "http://localhost:3000/BidPublicInfoService/getBidPblancListInfoServc?numOfRows=10&pageNo=1"
```

## Adding a New Proxied API

See [conventions](docs/conventions.md) for the direct-path allowlist and alias registration.
