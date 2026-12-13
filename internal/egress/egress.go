// Package egress guards the hub's requests to addresses people give it:
// connectors, model providers, embeddings and git provider APIs. An
// organization's admin is not the server's operator, so such a request
// must not reach the server's own network (cloud metadata, the database,
// other internal services) unless the operator allowed it.
//
// The check runs on the connection, against the address actually dialed,
// so it also covers names that resolve to an internal address, DNS
// rebinding and redirects.
package egress

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"
)

// Env holds extra allowed destinations, separated by commas.
const Env = "FIREGUILD_EGRESS_ALLOW"

// ErrBlocked is returned for a connection to an address that is not public
// and not allowed.
var ErrBlocked = errors.New("internal address")

// notPublic lists ranges that are not reachable on the internet or belong
// to the server's own network, beyond what netip classifies.
var notPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), // reserved and broadcast
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001::/32"), // Teredo
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("fec0::/10"),
}

var (
	nat64 = netip.MustParsePrefix("64:ff9b::/96")
	six4  = netip.MustParsePrefix("2002::/16")
)

// Public reports whether a is an address on the internet. IPv4 addresses
// written as IPv6 (mapped, NAT64, 6to4) are judged by the IPv4 inside.
func Public(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() ||
		a.IsInterfaceLocalMulticast() || a.IsMulticast() || a.IsUnspecified() {
		return false
	}
	for _, p := range notPublic {
		if p.Contains(a) {
			return false
		}
	}
	if a.Is6() {
		b := a.As16()
		switch {
		case nat64.Contains(a):
			return Public(netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}))
		case six4.Contains(a):
			return Public(netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]}))
		}
	}
	return true
}

// Policy says which non-public destinations the operator allowed. The zero
// value allows none.
type Policy struct {
	nets  []netip.Prefix
	hosts map[string]bool
}

// Parse reads allowed destinations: addresses (10.0.0.5), ranges
// (10.0.0.0/8) and host names (ollama). A name is allowed whatever it
// resolves to, so list only names the operator controls.
func Parse(entries ...string) (Policy, error) {
	var p Policy
	for _, e := range entries {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if pr, err := netip.ParsePrefix(e); err == nil {
			p.nets = append(p.nets, pr.Masked())
			continue
		}
		if a, err := netip.ParseAddr(strings.Trim(e, "[]")); err == nil {
			p.nets = append(p.nets, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
			continue
		}
		if strings.ContainsAny(e, "/:@ ") {
			return Policy{}, fmt.Errorf("egress: %q is not an address, a range or a host name", e)
		}
		if p.hosts == nil {
			p.hosts = map[string]bool{}
		}
		p.hosts[strings.ToLower(strings.TrimSuffix(e, "."))] = true
	}
	return p, nil
}

// FromEnv reads entries and adds those of FIREGUILD_EGRESS_ALLOW.
func FromEnv(entries ...string) (Policy, error) {
	return Parse(append(entries, strings.Split(os.Getenv(Env), ",")...)...)
}

// WithURLs allows the hosts of addresses the operator configured (the
// server's model providers and embeddings), so they keep working.
func (p Policy) WithURLs(raws ...string) Policy {
	out := Policy{nets: append([]netip.Prefix(nil), p.nets...), hosts: map[string]bool{}}
	for h := range p.hosts {
		out.hosts[h] = true
	}
	for _, raw := range raws {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			continue
		}
		if a, err := netip.ParseAddr(u.Hostname()); err == nil {
			out.nets = append(out.nets, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
			continue
		}
		out.hosts[strings.ToLower(u.Hostname())] = true
	}
	return out
}

// AllowsHost reports whether host (a name or a literal address) may be
// reached even if it is not public.
func (p Policy) AllowsHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if p.hosts[host] {
		return true
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return p.AllowsAddr(a)
	}
	return false
}

// AllowsAddr reports whether the hub may connect to a.
func (p Policy) AllowsAddr(a netip.Addr) bool {
	a = a.Unmap()
	if Public(a) {
		return true
	}
	for _, n := range p.nets {
		if n.Contains(a) {
			return true
		}
	}
	return false
}

type byName struct{}

// Transport dials only addresses the policy allows: public ones, the
// operator's ranges, and anything behind a host name the operator listed.
// It does not use HTTP(S)_PROXY: the proxy, not the hub, would then choose
// the address.
func (p Policy) Transport() *http.Transport {
	d := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
		ControlContext: func(ctx context.Context, _, address string, _ syscall.RawConn) error {
			if ctx.Value(byName{}) != nil {
				return nil
			}
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return fmt.Errorf("egress: %w", err)
			}
			if !p.AllowsAddr(ap.Addr()) {
				return fmt.Errorf("egress: refusing to connect to %s: %w (the operator can allow it with %s)", ap.Addr().Unmap(), ErrBlocked, Env)
			}
			return nil
		},
	}
	return &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if host, _, err := net.SplitHostPort(addr); err == nil && p.hosts[strings.ToLower(strings.TrimSuffix(host, "."))] {
				ctx = context.WithValue(ctx, byName{}, true)
			}
			return d.DialContext(ctx, network, addr)
		},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
}

// Client is an HTTP client over Transport that follows at most 5
// redirects, all on the first request's origin, so credentials in headers
// never travel to another server.
func (p Policy) Client(timeout time.Duration) *http.Client {
	return &http.Client{Transport: p.Transport(), Timeout: timeout, CheckRedirect: SameOrigin}
}

// SameOrigin is a CheckRedirect that stays on the first request's scheme
// and host, for at most 5 redirects.
func SameOrigin(r *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}
	if r.URL.Scheme != via[0].URL.Scheme || !strings.EqualFold(r.URL.Host, via[0].URL.Host) {
		return fmt.Errorf("redirected to another address (%s); not followed", r.URL.Host)
	}
	return nil
}

// Default is the client of a service built without one: it allows only
// what FIREGUILD_EGRESS_ALLOW lists (nothing if it is unset or invalid;
// the server refuses to start with an invalid one).
func Default(timeout time.Duration) *http.Client { return EnvPolicy().Client(timeout) }

// EnvPolicy is the policy of FIREGUILD_EGRESS_ALLOW alone.
func EnvPolicy() Policy {
	p, err := FromEnv()
	if err != nil {
		return Policy{}
	}
	return p
}

// IsZero reports whether p allows no internal destination.
func (p Policy) IsZero() bool { return len(p.nets) == 0 && len(p.hosts) == 0 }
