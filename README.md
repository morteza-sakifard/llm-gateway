# LLM Gateway

A lightweight LLM gateway written in Go, inspired by [LightLLM](https://github.com/ModelTC/lightllm). It exposes an **OpenAI-compatible API**, fronts multiple backend providers behind one public model namespace, and enforces per-API-key and per-team rate limits with full usage accounting.

An integrated **mock LLM server** (`cmd/mock-llm`) lets you run the whole stack — gateway plus a fake OpenAI-compatible backend — without any real model credentials.

## Features

- **OpenAI-compatible proxy** — `/v1/chat/completions` (streaming and non-streaming) and `/v1/models`
- **Multi-provider load balancing** — each public model maps to one or more providers, selected round-robin (shared counter in Redis)
- **Hot config reload** — configuration lives in etcd and is applied live via watch; invalid updates are rejected
- **Rate limiting** — per-key and per-team RPM/TPM sliding minute windows in Redis; `429` when exceeded
- **Usage accounting** — prompt/completion token totals per key and per team, recorded even for streaming responses (`include_usage` is forced upstream)
- **Admin API** — inspect teams, keys, models, usage, and probe provider health
- **Integrated mock backend** — Lorem-Ipsum responses with configurable token counts for testing

## Architecture

```
            ┌────────────────────────────────────────────┐
 clients ──►│              llm-gateway :8080             │──► etcd   (config source of truth + watch)
            │  auth → rate limit → provider selection    │──► Redis  (keys, teams, models, usage)
            └────────────────────────────────────────────┘
                                │
                                │  round-robin across configured providers
                ┌───────────────┼──────────────────┐
                ▼               ▼                  ▼
         mock-llm :9090    vLLM / OpenAI       any OpenAI-compatible
        (integrated)       compatible backend      backend
```

Request flow: the client authenticates with an API key, the gateway checks the key's allowed models and rate limits against Redis, rewrites the model name to the selected provider's name, forwards the request, then relays the response while extracting `usage` to update the key's and team's counters.

## Project layout

```
cmd/
  gateway/          # gateway binary
  mock-llm/         # integrated mock LLM backend binary
internal/
  config/           # configuration structs + validation (loaded from etcd)
  etcdconfig/       # reflection-based etcd loader/watcher (etcd: struct tags)
  storage/          # Redis store: keys, teams, models, usage counters
  ratelimit/        # per-key/per-team RPM+TPM limiter
  auth/             # bearer/API-key and admin middlewares
  llmapi/           # OpenAI chat-completions protocol types + usage parsing
  proxy/            # reverse proxy: provider selection, streaming relay
  admin/            # /admin HTTP handlers incl. health checks
  router/           # HTTP route wiring
  mockllm/          # mock LLM service + HTTP server
client/             # test scripts (Python test suite, bash smoke test)
scripts/
  seed-etcd.sh      # example: populate etcd with a working configuration
wrktest.lua         # wrk benchmark scenario
```

## Quick start

Prerequisites: Go 1.24+, running **Redis** and **etcd**.

### 1. Start infrastructure (Docker)

```bash
docker run -d --name redis -p 6379:6379 redis:7
docker run -d --name etcd -p 2379:2379 \
  -e ALLOW_NONE_AUTHENTICATION=yes quay.io/coreos/etcd:v3.5.14 \
  etcd --advertise-client-urls http://0.0.0.0:2379 --listen-client-urls http://0.0.0.0:2379
```

### 2. Seed the configuration into etcd

```bash
./scripts/seed-etcd.sh localhost:2379
```

The script registers a demo team with one API key (`token`), one public model (`mock`) pointing at the integrated mock server on `http://127.0.0.1:9090`, plus a Redis section at `/llm-gateway/config/redis`. See the script for the exact `etcdctl put` commands and adapt them.

### 3. Run the mock LLM backend

```bash
go run ./cmd/mock-llm -port 9090
# flags: -min-token N, -max-token N control response length
```

### 4. Run the gateway

```bash
go run ./cmd/gateway -port 8080 -etcd localhost:2379
```

`ADMIN_TOKEN` may be provided via environment or `.env` file (defaults to `admin-token`, see `.env.example`).

### 5. Send a request

```bash
# Models available to the key
curl -s -H "Authorization: Bearer token" http://localhost:8080/v1/models

# Non-streaming completion
curl -s -H "Authorization: Bearer token" -H "Content-Type: application/json" \
  -d '{"model":"mock","messages":[{"role":"user","content":"Hello!"}]}' \
  http://localhost:8080/v1/chat/completions

# Streaming completion
curl -sN -H "Authorization: Bearer token" -H "Content-Type: application/json" \
  -d '{"model":"mock","stream":true,"stream_options":{"include_usage":true},
       "messages":[{"role":"user","content":"Hello!"}]}' \
  http://localhost:8080/v1/chat/completions
```

## Configuration reference

Configuration is stored under the etcd prefix `/llm-gateway`. Scalars are plain values; slices (`models`, `providers`) are JSON documents.

| etcd key | type | description |
|---|---|---|
| `/config/redis/address` | string | Redis address, e.g. `localhost:6379` |
| `/config/redis/password` | string | Redis password (may be empty) |
| `/config/redis/database` | int | Redis database index |
| `/teams/<team>/rate_limit/requests_per_minute` | int | Team-wide RPM limit |
| `/teams/<team>/rate_limit/tokens_per_minute` | int | Team-wide TPM limit (`0` disables token cap) |
| `/teams/<team>/keys/<apiKey>/rate_limit/*` | int | Same limits per API key |
| `/teams/<team>/keys/<apiKey>/models` | JSON array | Public models the key may use |
| `/models/<model>/providers` | JSON array | `[{"name","url","token"}]` backends serving this model |

Validation rules enforced before any config is accepted:

- at least one team and one model
- every team has ≥ 1 key; every key has ≥ 1 allowed model and positive RPM
- TPM must be non-negative (`0` = unlimited tokens)
- every model has ≥ 1 provider; every provider has name, URL and token set

Changing any of these keys in etcd triggers an immediate hot reload. The update is validated first; invalid changes are logged and skipped so traffic keeps flowing with the last good config.

Note that provider `url` is the base URL of an OpenAI-compatible server; the gateway appends the original request path (e.g. `/v1/chat/completions`). Provider `name` is what the request body's `model` field is rewritten to.

## Admin API

All admin endpoints require `Authorization: Bearer <ADMIN_TOKEN>`.

| Endpoint | description |
|---|---|
| `GET /admin/health` | Gateway ↔ Redis connectivity |
| `GET /admin/health/models` | Probe every provider concurrently; returns status + latency |
| `GET /admin/teams` , `GET /admin/teams/{id}` | List teams / one team with its keys |
| `GET /admin/models` , `GET /admin/models/{name}` | List models / one model |
| `GET /admin/keys` , `GET /admin/teams/{teamID}/keys/{key}` | List all keys / one key |
| `GET /admin/usage` , `GET /admin/usage/{key}` | Usage counters for all keys / one key |

Example:

```bash
curl -s -H "Authorization: Bearer admin-token" http://localhost:8080/admin/health/models
```

## Rate limiting semantics

- Limits apply as fixed windows that reset lazily once the 60-second window has elapsed.
- A request is denied with `401` (unknown key), `403` (model not allowed for this key), or `429` (any rate limit exhausted).
- Token accounting happens after the backend responds: parsed from the non-streaming body, or from the final usage chunk in streaming mode. The gateway always requests `stream_options.include_usage` from the backend and strips that chunk unless the client itself asked for it.

## Benchmarking

With the gateway and mock backend running:

```bash
wrk -t4 -c100 -d30s -s wrktest.lua http://localhost:8080/v1/chat/completions
```

The Lua scenario sends chat completions for the `mock` model using key `token`; adjust both in `wrktest.lua`.
