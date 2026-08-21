// Package config loads and validates the gateway's JSON configuration.
package config

import (
	"encoding/json"
	"fmt"
	"os"
)

// AgentConfig describes one backend agent in the registry.
type AgentConfig struct {
	// Name is the unique registry key for this agent.
	Name string `json:"name"`
	// Endpoint is either an http(s) base URL of an OpenAI-compatible
	// backend, or a "builtin:<persona>" mock started in-process.
	Endpoint string `json:"endpoint"`
	// Model, if set, overrides the model field sent to the backend
	// (useful when proxying to Ollama, e.g. "llama3.2").
	Model string `json:"model,omitempty"`
	// Capabilities are the tags the semantic router scores against.
	Capabilities []string `json:"capabilities"`
	// Cost is a relative cost weight; the router divides the match
	// score by it, so cheaper agents win ties. Defaults to 1.
	Cost float64 `json:"cost,omitempty"`
	// Priority breaks exact score ties; higher wins.
	Priority int `json:"priority,omitempty"`
	// Fallbacks is an ordered list of agent names to try when this
	// agent's breaker is open or its call fails.
	Fallbacks []string `json:"fallbacks,omitempty"`
}

// CacheConfig configures the LRU response cache.
type CacheConfig struct {
	Size       int `json:"size"`
	TTLSeconds int `json:"ttl_seconds"`
}

// BreakerConfig configures the per-agent circuit breakers.
type BreakerConfig struct {
	FailureThreshold int `json:"failure_threshold"`
	CooldownSeconds  int `json:"cooldown_seconds"`
}

// Config is the top-level gateway configuration.
type Config struct {
	Listen                string        `json:"listen"`
	DefaultAgent          string        `json:"default_agent"`
	RequestTimeoutSeconds int           `json:"request_timeout_seconds"`
	Cache                 CacheConfig   `json:"cache"`
	Breaker               BreakerConfig `json:"breaker"`
	Agents                []AgentConfig `json:"agents"`
}

// Load reads, defaults, and validates a config file.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}

	if cfg.Listen == "" {
		cfg.Listen = ":8080"
	}
	if cfg.RequestTimeoutSeconds <= 0 {
		cfg.RequestTimeoutSeconds = 30
	}
	if cfg.Cache.Size <= 0 {
		cfg.Cache.Size = 128
	}
	if cfg.Cache.TTLSeconds <= 0 {
		cfg.Cache.TTLSeconds = 60
	}
	if cfg.Breaker.FailureThreshold <= 0 {
		cfg.Breaker.FailureThreshold = 3
	}
	if cfg.Breaker.CooldownSeconds <= 0 {
		cfg.Breaker.CooldownSeconds = 15
	}

	if len(cfg.Agents) == 0 {
		return nil, fmt.Errorf("config: at least one agent is required")
	}
	names := make(map[string]bool, len(cfg.Agents))
	for i := range cfg.Agents {
		a := &cfg.Agents[i]
		if a.Name == "" {
			return nil, fmt.Errorf("config: agent %d has no name", i)
		}
		if names[a.Name] {
			return nil, fmt.Errorf("config: duplicate agent name %q", a.Name)
		}
		names[a.Name] = true
		if a.Endpoint == "" {
			return nil, fmt.Errorf("config: agent %q has no endpoint", a.Name)
		}
		if a.Cost <= 0 {
			a.Cost = 1
		}
	}
	for _, a := range cfg.Agents {
		for _, f := range a.Fallbacks {
			if !names[f] {
				return nil, fmt.Errorf("config: agent %q lists unknown fallback %q", a.Name, f)
			}
			if f == a.Name {
				return nil, fmt.Errorf("config: agent %q lists itself as a fallback", a.Name)
			}
		}
	}
	if cfg.DefaultAgent != "" && !names[cfg.DefaultAgent] {
		return nil, fmt.Errorf("config: default_agent %q is not a registered agent", cfg.DefaultAgent)
	}
	return &cfg, nil
}
