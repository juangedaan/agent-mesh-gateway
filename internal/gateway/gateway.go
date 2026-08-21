// Package gateway wires the registry, semantic router, circuit breakers,
// fallback chains, and response cache behind an OpenAI-compatible HTTP
// front end.
package gateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/juangedaan/agent-mesh-gateway/internal/breaker"
	"github.com/juangedaan/agent-mesh-gateway/internal/cache"
	"github.com/juangedaan/agent-mesh-gateway/internal/config"
	"github.com/juangedaan/agent-mesh-gateway/internal/oai"
	"github.com/juangedaan/agent-mesh-gateway/internal/router"
)

const (
	maxRequestBody  = 1 << 20 // 1 MiB
	maxResponseBody = 4 << 20 // 4 MiB, non-streaming responses only
)

type cached struct {
	agent string
	body  []byte
}

// Gateway is the HTTP front end. It implements http.Handler.
type Gateway struct {
	cfg      *config.Config
	agents   map[string]config.AgentConfig
	routes   []router.Agent
	breakers map[string]*breaker.Breaker
	cache    *cache.Cache[cached]
	client   *http.Client
	timeout  time.Duration
	mux      *http.ServeMux
}

// New builds a Gateway from a validated config. Endpoints must already be
// resolved to http(s) URLs (main resolves builtin: mocks first).
func New(cfg *config.Config) *Gateway {
	g := &Gateway{
		cfg:      cfg,
		agents:   make(map[string]config.AgentConfig, len(cfg.Agents)),
		breakers: make(map[string]*breaker.Breaker, len(cfg.Agents)),
		cache: cache.New[cached](cfg.Cache.Size,
			time.Duration(cfg.Cache.TTLSeconds)*time.Second),
		client:  &http.Client{},
		timeout: time.Duration(cfg.RequestTimeoutSeconds) * time.Second,
		mux:     http.NewServeMux(),
	}
	for _, a := range cfg.Agents {
		g.agents[a.Name] = a
		g.routes = append(g.routes, router.Agent{
			Name:         a.Name,
			Capabilities: a.Capabilities,
			Cost:         a.Cost,
			Priority:     a.Priority,
		})
		g.breakers[a.Name] = breaker.New(cfg.Breaker.FailureThreshold,
			time.Duration(cfg.Breaker.CooldownSeconds)*time.Second)
	}
	g.mux.HandleFunc("POST /v1/chat/completions", g.handleChat)
	g.mux.HandleFunc("GET /v1/agents", g.handleAgents)
	g.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "ok")
	})
	return g
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mux.ServeHTTP(w, r)
}

// handleAgents reports the registry with live breaker states.
func (g *Gateway) handleAgents(w http.ResponseWriter, _ *http.Request) {
	type status struct {
		Name         string   `json:"name"`
		Endpoint     string   `json:"endpoint"`
		Capabilities []string `json:"capabilities"`
		Cost         float64  `json:"cost"`
		Priority     int      `json:"priority"`
		Fallbacks    []string `json:"fallbacks,omitempty"`
		Breaker      string   `json:"breaker"`
	}
	out := make([]status, 0, len(g.cfg.Agents))
	for _, a := range g.cfg.Agents {
		out = append(out, status{
			Name: a.Name, Endpoint: a.Endpoint, Capabilities: a.Capabilities,
			Cost: a.Cost, Priority: a.Priority, Fallbacks: a.Fallbacks,
			Breaker: g.breakers[a.Name].State().String(),
		})
	}
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.Encode(map[string]any{"agents": out})
}

func (g *Gateway) handleChat(w http.ResponseWriter, r *http.Request) {
	var req oai.ChatRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, maxRequestBody)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if len(req.Messages) == 0 {
		writeError(w, http.StatusBadRequest, "messages must not be empty")
		return
	}

	key := cacheKey(&req)
	if !req.Stream {
		if v, ok := g.cache.Get(key); ok {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Agent", v.agent)
			w.Header().Set("X-Cache", "HIT")
			w.Write(v.body)
			return
		}
	}

	chain := g.chain(routableText(req.Messages))
	if len(chain) == 0 {
		writeError(w, http.StatusBadGateway, "no agent matches this request and no default_agent is configured")
		return
	}

	var errs []string
	for _, name := range chain {
		agent := g.agents[name]
		br := g.breakers[name]
		if !br.Allow() {
			log.Printf("route: skipping %q (breaker %s)", name, br.State())
			errs = append(errs, fmt.Sprintf("%s: breaker %s", name, br.State()))
			continue
		}
		resp, err := g.call(r.Context(), agent, &req)
		if err != nil {
			br.Failure()
			log.Printf("route: %q failed: %v", name, err)
			errs = append(errs, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		br.Success()
		log.Printf("route: %q served the request", name)
		g.relay(w, resp, name, key, req.Stream)
		return
	}
	writeError(w, http.StatusBadGateway,
		"all candidate agents failed: "+strings.Join(errs, "; "))
}

// chain returns the ordered candidate list: the router's pick (or the
// configured default when nothing matches) followed by its fallbacks.
func (g *Gateway) chain(text string) []string {
	var first string
	if idx := router.Pick(text, g.routes); idx >= 0 {
		first = g.routes[idx].Name
	} else if g.cfg.DefaultAgent != "" {
		first = g.cfg.DefaultAgent
	} else {
		return nil
	}
	names := []string{first}
	seen := map[string]bool{first: true}
	for _, f := range g.agents[first].Fallbacks {
		if !seen[f] {
			seen[f] = true
			names = append(names, f)
		}
	}
	return names
}

// call forwards the request to one agent and returns the backend response
// on HTTP 200, an error otherwise.
func (g *Gateway) call(ctx context.Context, a config.AgentConfig, req *oai.ChatRequest) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	out := *req
	if a.Model != "" {
		out.Model = a.Model
	}
	body, err := json.Marshal(&out)
	if err != nil {
		cancel()
		return nil, err
	}
	url := strings.TrimRight(a.Endpoint, "/") + "/v1/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		cancel()
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := g.client.Do(httpReq)
	if err != nil {
		cancel()
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		cancel()
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	// Tie the timeout to the response body's lifetime.
	resp.Body = &cancelBody{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

// relay copies a successful backend response to the client, caching
// non-streaming bodies.
func (g *Gateway) relay(w http.ResponseWriter, resp *http.Response, agent, key string, stream bool) {
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("X-Agent", agent)
	if stream {
		w.Header().Set("X-Cache", "BYPASS") // streaming responses are not cached
		fw := io.Writer(w)
		if f, ok := w.(http.Flusher); ok {
			fw = flushWriter{w: w, f: f}
		}
		io.Copy(fw, resp.Body)
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
	if err != nil {
		writeError(w, http.StatusBadGateway, "reading backend response: "+err.Error())
		return
	}
	g.cache.Put(key, cached{agent: agent, body: body})
	w.Header().Set("X-Cache", "MISS")
	w.Write(body)
}

// cacheKey hashes the normalized request: model plus each message's role
// and whitespace-collapsed, lowercased content. Stream flag is excluded
// (streaming bypasses the cache anyway).
func cacheKey(req *oai.ChatRequest) string {
	h := sha256.New()
	io.WriteString(h, strings.ToLower(strings.TrimSpace(req.Model)))
	for _, m := range req.Messages {
		io.WriteString(h, "\x00"+strings.ToLower(m.Role)+"\x01")
		io.WriteString(h, strings.ToLower(strings.Join(strings.Fields(m.Content), " ")))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// routableText is the text the router scores: user and system content.
func routableText(msgs []oai.Message) string {
	var parts []string
	for _, m := range msgs {
		if m.Role == "user" || m.Role == "system" {
			parts = append(parts, m.Content)
		}
	}
	return strings.Join(parts, " ")
}

func writeError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{"message": msg, "type": "gateway_error"},
	})
}

type flushWriter struct {
	w io.Writer
	f http.Flusher
}

func (fw flushWriter) Write(p []byte) (int, error) {
	n, err := fw.w.Write(p)
	fw.f.Flush()
	return n, err
}

type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelBody) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}
