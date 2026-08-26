#!/bin/bash
# Seeds a demo gateway configuration into etcd.
#
# Usage:   ./scripts/seed-etcd.sh [etcd-endpoint]
# Example: ./scripts/seed-etcd.sh localhost:2379
#
# After seeding:
#   go run ./cmd/mock-llm -port 9090
#   go run ./cmd/gateway -port 8080 -etcd localhost:2379
# and call the gateway with "Authorization: Bearer token".

set -euo pipefail

ENDPOINT="${1:-localhost:2379}"
PREFIX="/llm-gateway"

put() {
  etcdctl --endpoints="$ENDPOINT" put "$PREFIX/$1" "$2"
}

echo "Seeding demo configuration into etcd at $ENDPOINT ..."

# --- Redis (runtime store) ---
put config/redis/address localhost:6379
put config/redis/password ""
put config/redis/database 0

# --- Team: research ---
put teams/research/rate_limit/requests_per_minute 600
put teams/research/rate_limit/tokens_per_minute 200000

# --- API key "token" of team research ---
put teams/research/keys/token/rate_limit/requests_per_minute 100
put teams/research/keys/token/rate_limit/tokens_per_minute 50000
# JSON array: public models this key may use
put teams/research/keys/token/models '["mock"]'

# --- Public model "mock" served by the integrated mock LLM backend ---
# Provider URL is the OpenAI-compatible base; the gateway appends the request path.
put models/mock/providers '[{"name":"mock","url":"http://127.0.0.1:9090","token":"sk-mock"}]'

echo "Done. Configuration stored under $PREFIX."
