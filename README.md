# apis-data-spcdeinfoservice

Server-to-server proxy for Korean public data APIs ([data.go.kr](https://data.go.kr)).
It authenticates callers with `x-api-key` and injects the upstream service key.
Production runs on k-server behind a Cloudflare Tunnel at
`https://opendata-proxy.kadragon.work`. See the [runbook](docs/runbook.md).

## Proxy Routes

Use a bodyless GET with a request URI of at most 8 KiB. Browser CORS is disabled.
Direct paths on `https://apis.data.go.kr` are limited to operations under these services:

- `/B553457/cultureinfo/`
- `/B551011/KorService2/`
- `/1230000/ao/PubDataOpnStdService/`
- `/1230000/ad/BidPublicInfoService/`

```bash
curl -H "x-api-key: YOUR_API_KEY" \
  "http://localhost:3000/B551011/KorService2/areaCode2?MobileOS=ETC&MobileApp=Example"
```

**Short aliases** (kept for backward compatibility):

| Route | Description | Upstream API |
|---|---|---|
| `/SpcdeInfoService` | Korean special day info (holidays, anniversaries, 24 divisions) | `B090041/openapi/service/SpcdeInfoService` |
| `/GetSecuritiesProductInfoService` | Securities price info (ETF, ETN, ELW) | `1160100/service/GetSecuritiesProductInfoService` |
| `/BidPublicInfoService` | Public bid/procurement info (construction, service, goods, etc.) | `1230000/ad/BidPublicInfoService` |
| `/KorService2` | Tourism API | `B551011/KorService2` |
| `/PubDataOpnStdService` | Nara-jangteo open standard | `1230000/ao/PubDataOpnStdService` |
| `/sjFestival` | Sejong festival info | `5690000/sjFestival` |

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
  "http://localhost:3000/SpcdeInfoService/getRestDeInfo?solYear=2026&solMonth=01"

curl -H "x-api-key: YOUR_API_KEY" \
  "http://localhost:3000/BidPublicInfoService/getBidPblancListInfoCnstwk?numOfRows=10&pageNo=1"
```

## Adding a New Proxied API

See [conventions](docs/conventions.md) for the direct-path allowlist and alias registration.
