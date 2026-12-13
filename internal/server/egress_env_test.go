package server

import (
	"os"
	"testing"

	"github.com/phmotad/fireguild/internal/config"
	"github.com/phmotad/fireguild/internal/egress"
	"github.com/phmotad/fireguild/internal/llm"
)

// The tests talk to servers on this machine, which the hub refuses by
// default (package egress).
func init() { os.Setenv(egress.Env, "127.0.0.0/8,::1,localhost") }

func TestEgressPolicy(t *testing.T) {
	cfg := config.Default(t.TempDir())
	cfg.Egress.Allow = []string{"10.1.0.0/16"}
	cfg.Memory.Embeddings.BaseURL = "http://embed.lan:8000/v1"
	cfg.LLM.Providers = []llm.ProviderConfig{{Name: "gpu", Preset: "custom", BaseURL: "http://192.168.7.7:8000/v1"}, {Name: "local", Preset: "ollama"}}
	t.Setenv(egress.Env, "redis")
	p, err := egressPolicy(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]bool{
		"10.1.2.3": true, "redis": true, "embed.lan": true, "192.168.7.7": true, "ollama": true,
		"10.2.0.1": false, "169.254.169.254": false, "127.0.0.1": false, "192.168.7.8": false,
	} {
		if p.AllowsHost(host) != want {
			t.Errorf("AllowsHost(%s) = %v, want %v", host, !want, want)
		}
	}
	cfg.Egress.Allow = []string{"http://bad"}
	if _, err := egressPolicy(cfg); err == nil {
		t.Error("an invalid egress.allow was accepted")
	}
}
