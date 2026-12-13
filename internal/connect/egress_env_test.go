package connect

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/phmotad/fireguild/internal/egress"
)

// The tests talk to servers on this machine, which the hub refuses by
// default (package egress).
func init() { os.Setenv(egress.Env, "127.0.0.0/8,::1,localhost") }

// Without an allow list, as on a hub with the default configuration, an
// organization cannot point a connector at the hub's network.
func TestConnectorEgress(t *testing.T) {
	ctx := context.Background()
	svc, st := setup(t)
	tr := newTracker(t)
	strict := New(st.DB(), Options{Box: svc.box, HTTP: egress.Policy{}.Client(0)})
	t.Cleanup(strict.Close)

	_, err := strict.Save(ctx, "acme", Input{Slug: "tracker", URL: tr.srv.URL + "/mcp"}, "bob", true)
	if err == nil {
		_, err = strict.Sync(ctx, "acme", "tracker", "")
	}
	if err == nil || !strings.Contains(err.Error(), "internal address") {
		t.Fatalf("MCP connector to 127.0.0.1: %v", err)
	}
	_, err = strict.Save(ctx, "acme", Input{Slug: "meta", Kind: KindOpenAPI, URL: "http://169.254.169.254/latest/openapi.json"}, "bob", true)
	if err == nil || !strings.Contains(err.Error(), "internal address") {
		t.Fatalf("OpenAPI document at the metadata address: %v", err)
	}
}
