package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

// client is what the authorization server knows about a client.
type client struct {
	ID           string
	Name         string
	RedirectURIs []string
	// Metadata says the client was identified by a metadata document URL.
	Metadata bool
}

// validRedirectURI applies the registration rules: https, http on a
// loopback address (native apps, RFC 8252), or a private-use scheme such as
// cursor://. Fragments are never allowed.
func validRedirectURI(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Fragment != "" {
		return fmt.Errorf("invalid redirect_uri %q", raw)
	}
	switch u.Scheme {
	case "https":
		if u.Host == "" {
			return fmt.Errorf("invalid redirect_uri %q", raw)
		}
	case "http":
		if !isLoopback(u.Hostname()) {
			return fmt.Errorf("redirect_uri %q: http is only allowed on a loopback address", raw)
		}
	case "javascript", "data", "file", "vbscript":
		return fmt.Errorf("redirect_uri %q: scheme not allowed", raw)
	}
	return nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// matchRedirect compares a requested redirect URI with a registered one.
// Loopback http URIs match on any port, as native apps pick a free port.
func matchRedirect(registered, requested string) bool {
	if registered == requested {
		return true
	}
	r, err1 := url.Parse(registered)
	q, err2 := url.Parse(requested)
	if err1 != nil || err2 != nil || r.Scheme != "http" || q.Scheme != "http" {
		return false
	}
	return isLoopback(r.Hostname()) && r.Hostname() == q.Hostname() && r.Path == q.Path && r.RawQuery == q.RawQuery
}

func (c client) allows(redirect string) bool {
	for _, r := range c.RedirectURIs {
		if matchRedirect(r, redirect) {
			return true
		}
	}
	return false
}

// isMetadataURL reports whether a client_id is a Client ID Metadata Document URL.
func isMetadataURL(id string) bool {
	u, err := url.Parse(id)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.Path != "" && u.Path != "/" && u.Fragment == ""
}

// metadataDoc is the subset of a Client ID Metadata Document we use.
type metadataDoc struct {
	ClientID     string   `json:"client_id"`
	ClientName   string   `json:"client_name"`
	RedirectURIs []string `json:"redirect_uris"`
}

// cimd fetches and caches client metadata documents.
type cimd struct {
	fetch func(ctx context.Context, url string) ([]byte, error)
	ttl   time.Duration

	mu    sync.Mutex
	cache map[string]cimdEntry
}

type cimdEntry struct {
	c   client
	exp time.Time
}

func (m *cimd) get(ctx context.Context, id string) (client, error) {
	m.mu.Lock()
	e, ok := m.cache[id]
	m.mu.Unlock()
	if ok && time.Now().Before(e.exp) {
		return e.c, nil
	}
	body, err := m.fetch(ctx, id)
	if err != nil {
		return client{}, fmt.Errorf("client metadata document: %w", err)
	}
	var doc metadataDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return client{}, fmt.Errorf("client metadata document is not valid JSON: %w", err)
	}
	if doc.ClientID != id {
		return client{}, errors.New("client metadata document: client_id does not match its URL")
	}
	if doc.ClientName == "" || len(doc.RedirectURIs) == 0 {
		return client{}, errors.New("client metadata document needs client_name and redirect_uris")
	}
	for _, r := range doc.RedirectURIs {
		if err := validRedirectURI(r); err != nil {
			return client{}, err
		}
	}
	c := client{ID: id, Name: doc.ClientName, RedirectURIs: doc.RedirectURIs, Metadata: true}
	m.mu.Lock()
	if m.cache == nil {
		m.cache = map[string]cimdEntry{}
	}
	m.cache[id] = cimdEntry{c: c, exp: time.Now().Add(m.ttl)}
	m.mu.Unlock()
	return c, nil
}

// safeFetch downloads a metadata document with SSRF protections: https
// only, public addresses only (checked on the connected IP, so DNS
// rebinding does not help), no redirects, a short timeout and a size cap.
func safeFetch(ctx context.Context, rawURL string) ([]byte, error) {
	if !isMetadataURL(rawURL) {
		return nil, errors.New("client_id must be an https URL with a path")
	}
	dialer := &net.Dialer{
		Timeout: 5 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if ip == nil || !publicIP(ip) {
				return fmt.Errorf("refusing to fetch client metadata from non-public address %s", host)
			}
			return nil
		},
	}
	hc := &http.Client{
		Timeout:       10 * time.Second,
		Transport:     &http.Transport{DialContext: dialer.DialContext, TLSHandshakeTimeout: 5 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", rawURL, resp.Status)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" && !strings.Contains(ct, "json") {
		return nil, fmt.Errorf("GET %s: content type %s is not JSON", rawURL, ct)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10+1))
	if err != nil {
		return nil, err
	}
	if len(b) > 64<<10 {
		return nil, errors.New("client metadata document is larger than 64 KiB")
	}
	return b, nil
}

func publicIP(ip net.IP) bool {
	return !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() ||
		// Carrier-grade NAT and IPv4-mapped forms of the above are not public either.
		(ip.To4() != nil && ip.To4()[0] == 100 && ip.To4()[1]&0xc0 == 64))
}
