// Package mockagent provides small in-process OpenAI-compatible backends
// so the gateway demo runs fully offline. Each persona answers
// /v1/chat/completions in both JSON and SSE-streaming form.
package mockagent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/juangedaan/agent-mesh-gateway/internal/oai"
)

// Persona describes one mock backend.
type Persona struct {
	Name  string
	Model string
	Reply func(prompt string) string
	Fail  int // if non-zero, every request fails with this HTTP status
}

var builtins = map[string]Persona{
	"builtin:coder": {
		Name:  "coder",
		Model: "mock-coder",
		Reply: func(prompt string) string {
			return fmt.Sprintf(
				"Mock coder agent here. For %q I would start with:\n\n```go\nfunc solve() error {\n\t// TODO: real implementation\n\treturn nil\n}\n```\nThen add a table-driven test before touching anything else.",
				clip(prompt, 60))
		},
	},
	"builtin:summarizer": {
		Name:  "summarizer",
		Model: "mock-summarizer",
		Reply: func(prompt string) string {
			return "Mock summarizer agent. TL;DR: " + clip(prompt, 80) +
				" — key points condensed into one line, as requested."
		},
	},
	"builtin:general": {
		Name:  "general",
		Model: "mock-general",
		Reply: func(prompt string) string {
			return "Mock general agent responding to: " + clip(prompt, 100) +
				". I handle whatever the specialists cannot."
		},
	},
	// A backend that is always down, to demonstrate fallback chains and
	// circuit breaking without any external moving parts.
	"builtin:down": {Name: "down", Model: "mock-down", Fail: http.StatusServiceUnavailable},
}

// Builtin returns the persona for a "builtin:<name>" endpoint, if any.
func Builtin(endpoint string) (Persona, bool) {
	p, ok := builtins[endpoint]
	return p, ok
}

// Handler returns an http.Handler serving POST /v1/chat/completions for
// the given persona.
func Handler(p Persona) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if p.Fail != 0 {
			http.Error(w, fmt.Sprintf(`{"error":{"message":"mock backend %q is down"}}`, p.Name), p.Fail)
			return
		}
		var req oai.ChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, `{"error":{"message":"bad request body"}}`, http.StatusBadRequest)
			return
		}
		prompt := lastUserMessage(req.Messages)
		reply := p.Reply(prompt)
		id := fmt.Sprintf("chatcmpl-mock-%d", time.Now().UnixNano())
		if req.Stream {
			streamReply(w, id, p.Model, reply)
			return
		}
		resp := oai.ChatResponse{
			ID:      id,
			Object:  "chat.completion",
			Created: time.Now().Unix(),
			Model:   p.Model,
			Choices: []oai.Choice{{
				Message:      oai.Message{Role: "assistant", Content: reply},
				FinishReason: "stop",
			}},
			Usage: oai.Usage{
				PromptTokens:     len(strings.Fields(prompt)),
				CompletionTokens: len(strings.Fields(reply)),
				TotalTokens:      len(strings.Fields(prompt)) + len(strings.Fields(reply)),
			},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	})
	return mux
}

func streamReply(w http.ResponseWriter, id, model, reply string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	flusher, _ := w.(http.Flusher)
	send := func(c oai.Chunk) {
		b, _ := json.Marshal(c)
		fmt.Fprintf(w, "data: %s\n\n", b)
		if flusher != nil {
			flusher.Flush()
		}
	}
	words := strings.Fields(reply)
	const perChunk = 4
	for i := 0; i < len(words); i += perChunk {
		end := min(i+perChunk, len(words))
		content := strings.Join(words[i:end], " ")
		if end < len(words) {
			content += " "
		}
		send(oai.Chunk{
			ID: id, Object: "chat.completion.chunk", Created: time.Now().Unix(), Model: model,
			Choices: []oai.ChunkChoice{{Delta: oai.Delta{Content: content}}},
		})
		time.Sleep(15 * time.Millisecond) // make streaming visible in the demo
	}
	stop := "stop"
	send(oai.Chunk{
		ID: id, Object: "chat.completion.chunk", Created: time.Now().Unix(), Model: model,
		Choices: []oai.ChunkChoice{{Delta: oai.Delta{}, FinishReason: &stop}},
	})
	fmt.Fprint(w, "data: [DONE]\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}

func lastUserMessage(msgs []oai.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" {
			return msgs[i].Content
		}
	}
	return ""
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
