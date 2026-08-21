// Command gateway runs the agent-mesh gateway: it starts any builtin mock
// agents referenced by the config, then serves the OpenAI-compatible
// front end.
package main

import (
	"flag"
	"log"
	"net"
	"net/http"
	"strings"

	"github.com/juangedaan/agent-mesh-gateway/internal/config"
	"github.com/juangedaan/agent-mesh-gateway/internal/gateway"
	"github.com/juangedaan/agent-mesh-gateway/internal/mockagent"
)

func main() {
	configPath := flag.String("config", "config.json", "path to JSON config file")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	// Resolve builtin: endpoints to in-process mock servers on loopback.
	for i := range cfg.Agents {
		a := &cfg.Agents[i]
		if p, ok := mockagent.Builtin(a.Endpoint); ok {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				log.Fatalf("start mock agent %q: %v", a.Name, err)
			}
			go http.Serve(ln, mockagent.Handler(p))
			log.Printf("mock agent %q (%s) listening on %s", a.Name, a.Endpoint, ln.Addr())
			a.Endpoint = "http://" + ln.Addr().String()
			continue
		}
		if !strings.HasPrefix(a.Endpoint, "http://") && !strings.HasPrefix(a.Endpoint, "https://") {
			log.Fatalf("agent %q: endpoint %q is neither http(s) nor a known builtin", a.Name, a.Endpoint)
		}
	}

	log.Printf("gateway listening on %s (%d agents)", cfg.Listen, len(cfg.Agents))
	if err := http.ListenAndServe(cfg.Listen, gateway.New(cfg)); err != nil {
		log.Fatal(err)
	}
}
