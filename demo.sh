#!/usr/bin/env bash
# Offline demo: builds the gateway, starts it with the sample config
# (all backends are in-process mocks), and exercises routing, streaming,
# caching, fallback, and circuit breaking.
set -euo pipefail
cd "$(dirname "$0")"

PORT="${PORT:-8080}"
BASE="http://localhost:$PORT"

go build -o bin/gateway ./cmd/gateway
./bin/gateway -config config.json &
GW_PID=$!
trap 'kill "$GW_PID" 2>/dev/null' EXIT

for _ in $(seq 1 50); do
  curl -sf "$BASE/healthz" >/dev/null 2>&1 && break
  sleep 0.1
done

chat() { # chat <json-body> [curl-extra-args...]
  local body=$1; shift
  curl -s -D /tmp/demo_headers "$@" "$BASE/v1/chat/completions" \
    -H 'Content-Type: application/json' -d "$body"
  echo
  grep -iE '^(x-agent|x-cache)' /tmp/demo_headers | tr -d '\r'
}

echo
echo "=== 1. Semantic routing: code prompt -> coder agent (non-streaming) ==="
chat '{"model":"auto","messages":[{"role":"user","content":"Write a Go function to reverse a linked list and debug the bug"}]}'

echo
echo "=== 2. Same request again -> served from LRU cache (X-Cache: HIT) ==="
chat '{"model":"auto","messages":[{"role":"user","content":"Write a Go function to reverse a linked list and debug the bug"}]}'

echo
echo "=== 3. Streaming SSE: summarization prompt -> summarizer agent ==="
chat '{"model":"auto","stream":true,"messages":[{"role":"user","content":"Summarize this article about container schedulers in one short summary"}]}' -N

echo
echo "=== 4. Fallback chain: research agent backend is down -> general answers ==="
chat '{"model":"auto","messages":[{"role":"user","content":"Research the facts and sources on quantum key distribution"}]}'

echo
echo "=== 5. Repeat until the research breaker opens (failure_threshold=3) ==="
chat '{"model":"auto","messages":[{"role":"user","content":"Research more facts and sources please, second try"}]}' >/dev/null
chat '{"model":"auto","messages":[{"role":"user","content":"Research more facts and sources please, third try"}]}' >/dev/null
echo "(two more research requests sent; breaker should now be open)"

echo
echo "=== 6. Registry status with live breaker states ==="
curl -s "$BASE/v1/agents"

echo
echo "=== 7. With the breaker open, research requests skip straight to fallback ==="
chat '{"model":"auto","messages":[{"role":"user","content":"Research the facts and cite sources on sea level rise"}]}'

echo
echo "demo complete"
