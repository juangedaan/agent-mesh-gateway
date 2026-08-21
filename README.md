# agent-mesh-gateway

![Architecture banner](banner.svg)

A gateway for heterogeneous agent fleets, written in Go with the standard
library only. It exposes an OpenAI-compatible `/v1/chat/completions` front
end (JSON and SSE streaming), routes each request to the best backend agent
by scoring the request text against per-agent capability tags, and wraps
every backend in a circuit breaker with configurable fallback chains and an
LRU+TTL response cache. It ships with in-process mock agents so the full
demo runs offline, and it can proxy to any real OpenAI-compatible backend
(e.g. Ollama) via config.

```mermaid
flowchart LR
    C[Client] -->|POST /v1/chat/completions<br/>JSON or SSE| GW[Gateway]
    GW --> K{Cache lookup<br/>non-streaming only}
    K -->|hit| C
    K -->|miss| R[Semantic router<br/>TF score vs capability tags,<br/>weighted by cost, priority tie-break]
    R --> CB{Circuit breaker<br/>per agent}
    CB -->|closed / half-open probe| A[Chosen agent]
    CB -->|open or call fails| FB[Fallback chain<br/>next configured agent]
    FB --> CB
    A -->|200| REL[Relay: stream SSE through,<br/>or cache JSON body]
    REL --> C
    subgraph Backends
        A1[coder mock]
        A2[summarizer mock]
        A3[general mock]
        A4[research mock - always down]
        A5[any OpenAI-compatible<br/>backend, e.g. Ollama]
    end
    A -.-> Backends
```

## Project structure

```
cmd/gateway/          entry point: loads config, starts builtin mocks, serves HTTP
internal/config/      JSON config loading, defaults, validation
internal/router/      capability-tag semantic router (TF scoring) + tests
internal/breaker/     circuit breaker (closed/open/half-open) + tests
internal/cache/       generic LRU cache with TTL + tests
internal/gateway/     HTTP front end: routing, fallback, relay, caching
internal/mockagent/   in-process OpenAI-compatible mock backends
internal/oai/         shared OpenAI chat-completions wire types
config.json           sample registry: coder, summarizer, research (down), general
demo.sh               offline end-to-end demo
```

## Usage

Requires Go 1.27+.

```sh
go test ./...            # router, breaker, cache unit tests
go run ./cmd/gateway     # starts on :8080 with config.json
```

Then, in another terminal:

```sh
# Routed by capability tags to the coder mock; X-Agent / X-Cache headers show the decision
curl -si localhost:8080/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{"model":"auto","messages":[{"role":"user","content":"Write a Go function to reverse a linked list"}]}'

# Streaming (SSE)
curl -sN localhost:8080/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{"model":"auto","stream":true,"messages":[{"role":"user","content":"Summarize this article"}]}'

# Registry with live circuit-breaker states
curl -s localhost:8080/v1/agents
```

Or run the whole scripted demo (routing, cache hit, streaming, fallback,
breaker opening) in one go:

```sh
./demo.sh
```

The sample config's `research` agent points at a builtin backend that is
always down, so research-flavored prompts demonstrate the fallback chain,
and after three failures the breaker opens (visible in `/v1/agents`).

## How routing works

The router tokenizes the user/system text and computes a term-frequency
score against each agent's `capabilities` tags, divides it by the agent's
`cost` weight, and breaks ties by `priority` (then name, for determinism).
If nothing matches, the request goes to `default_agent`. The chosen agent's
breaker gates the call; on an open breaker or a failed call the gateway
walks the agent's `fallbacks` list in order. Non-streaming responses are
cached (LRU with TTL) under a hash of the normalized request; streaming
responses bypass the cache.

This is deliberately simple keyword-level "semantic" routing — no
embeddings, no external services — so it stays dependency-free and fully
testable.

## Pointing at real backends (Ollama)

Any agent's `endpoint` can be an OpenAI-compatible base URL instead of a
`builtin:` mock. For a local [Ollama](https://ollama.com) instance:

```json
{
  "name": "coder",
  "endpoint": "http://localhost:11434",
  "model": "qwen2.5-coder",
  "capabilities": ["code", "golang", "python", "debug"],
  "cost": 2.0,
  "priority": 5,
  "fallbacks": ["general"]
}
```

The gateway posts to `<endpoint>/v1/chat/completions` and, when `model` is
set, overrides the model field on the way through. Streaming and
non-streaming both work; mocks and real backends can be mixed in one fleet.

## Limitations

- Routing is keyword TF scoring, not embedding similarity.
- Only non-streaming responses are cached.
- Any non-200 backend status counts as a breaker failure.
- No auth on the gateway itself; put it behind something if exposed.
