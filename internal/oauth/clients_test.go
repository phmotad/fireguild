package oauth

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestRedirectRules(t *testing.T) {
	for uri, ok := range map[string]bool{
		"https://app.example.com/cb":   true,
		"http://127.0.0.1:33418/cb":    true,
		"http://localhost/cb":          true,
		"http://[::1]:5000/cb":         true,
		"cursor://anysphere.cursor/cb": true,
		"http://evil.example.com/cb":   false,
		"https://app.example.com/cb#x": false,
		"javascript:alert(1)":          false,
		"not a url":                    false,
	} {
		if err := validRedirectURI(uri); (err == nil) != ok {
			t.Errorf("validRedirectURI(%q) = %v, want ok=%v", uri, err, ok)
		}
	}
	c := client{RedirectURIs: []string{"http://127.0.0.1/callback", "https://app.example.com/cb"}}
	for uri, ok := range map[string]bool{
		"http://127.0.0.1:61234/callback": true, // loopback: any port
		"http://127.0.0.1/other":          false,
		"https://app.example.com/cb":      true,
		"https://app.example.com:444/cb":  false,
		"http://localhost/callback":       false, // host must match too
	} {
		if c.allows(uri) != ok {
			t.Errorf("allows(%q) != %v", uri, ok)
		}
	}
}

func TestClientMetadataDocument(t *testing.T) {
	const id = "https://client.example.com/mcp-client.json"
	docs := map[string]string{
		id:                                      `{"client_id":"` + id + `","client_name":"Example","redirect_uris":["http://127.0.0.1/cb"]}`,
		"https://client.example.com/wrong.json": `{"client_id":"https://elsewhere.example.com/x.json","client_name":"X","redirect_uris":["http://127.0.0.1/cb"]}`,
		"https://client.example.com/bad.json":   `{"client_id":"https://client.example.com/bad.json","client_name":"X","redirect_uris":["http://evil.example.com/cb"]}`,
	}
	fetches := 0
	m := &cimd{ttl: time.Hour, fetch: func(_ context.Context, u string) ([]byte, error) {
		fetches++
		return []byte(docs[u]), nil
	}}
	c, err := m.get(context.Background(), id)
	if err != nil || c.Name != "Example" || !c.allows("http://127.0.0.1:4000/cb") {
		t.Fatalf("valid document: %+v %v", c, err)
	}
	if _, err := m.get(context.Background(), id); err != nil || fetches != 1 {
		t.Fatalf("documents are cached, fetched %d times", fetches)
	}
	if _, err := m.get(context.Background(), "https://client.example.com/wrong.json"); err == nil {
		t.Fatal("client_id must match the document URL")
	}
	if _, err := m.get(context.Background(), "https://client.example.com/bad.json"); err == nil {
		t.Fatal("documents with unsafe redirect URIs are refused")
	}
	if isMetadataURL("http://client.example.com/x.json") || isMetadataURL("https://client.example.com") || !isMetadataURL(id) {
		t.Fatal("only https URLs with a path are metadata document URLs")
	}
}

func TestSafeFetchRefusesInternalAddresses(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "10.0.0.5", "192.168.1.1", "169.254.169.254", "::1", "fd00::1", "100.64.0.1", "0.0.0.0"} {
		if publicIP(net.ParseIP(ip)) {
			t.Errorf("%s must not count as public", ip)
		}
	}
	if !publicIP(net.ParseIP("1.1.1.1")) {
		t.Error("1.1.1.1 is public")
	}
	if _, err := safeFetch(context.Background(), "https://127.0.0.1/client.json"); err == nil {
		t.Fatal("fetching a loopback address must fail")
	}
}
