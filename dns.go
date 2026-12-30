package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const maxDNSCacheEntries = 1024

type dnsAnswer struct {
	server int
	ips    []string
	ttl    time.Duration
	err    error
}

// Collect nearby answers from the same scope. Never wait out a stalled
// resolver, or start extra queries after the first usable response.
func collectDNSAnswers(ctx context.Context, results <-chan dnsAnswer, pending int, retry func(int) int) ([]string, time.Duration, error) {
	var sets [][]string
	var ttl time.Duration
	var failures []error
	var grace <-chan time.Time
	for pending > 0 {
		select {
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		case <-grace:
			return interleaveAddresses(sets), ttl, nil
		case a := <-results:
			pending--
			if a.err != nil || len(a.ips) == 0 {
				if a.err == nil {
					a.err = errors.New("empty DNS answer")
				}
				failures = append(failures, a.err)
				if len(sets) == 0 && retry != nil {
					pending += retry(a.server)
				}
				continue
			}
			if len(sets) == 0 {
				ttl = a.ttl
				if pending > 0 {
					grace = time.After(15 * time.Millisecond)
				}
			}
			ttl = min(ttl, a.ttl)
			sets = append(sets, a.ips)
		}
	}
	if len(sets) > 0 {
		return interleaveAddresses(sets), ttl, nil
	}
	if len(failures) == 0 {
		return nil, 0, errors.New("no DNS answers")
	}
	return nil, 0, errors.Join(failures...)
}

type dnsBinding struct {
	endpoint  string
	bootstrap string
	info      interfaceInfo
}

type dnsCacheKey struct {
	binding dnsBinding
	host    string
}

type dnsCacheEntry struct {
	iface, source string
	ips           []string
	expires       time.Time
}

type routedDNSResolver struct {
	portalLookup func(context.Context, string, string) ([]string, error)
	systemLookup func(context.Context, string) ([]net.IPAddr, error)
	mu           sync.Mutex
	generation   uint64
	cache        map[dnsCacheKey]dnsCacheEntry
	clients      map[dnsBinding]*http.Client
	now          func() time.Time
	fixed        bool
	newClient    func(string, []string, interfaceInfo) *http.Client
}

func newRoutedDNSResolver() *routedDNSResolver {
	return &routedDNSResolver{
		systemLookup: net.DefaultResolver.LookupIPAddr,
		cache:        make(map[dnsCacheKey]dnsCacheEntry), clients: make(map[dnsBinding]*http.Client),
		now: time.Now, newClient: newBoundDNSClient,
	}
}

func (p *ProxyServer) initDNS() {
	p.dnsOnce.Do(func() {
		p.fixedDNS = newRoutedDNSResolver()
		p.fixedDNS.fixed = true
		p.fixedDNS.newClient = newFixedDNSClient
		if p.dns == nil {
			p.dns = newRoutedDNSResolver()
		}
		if p.dns.portalLookup == nil {
			p.dns.portalLookup = p.lookupPortalDNS
		}
	})
}
func (p *ProxyServer) dnsResolver() *routedDNSResolver {
	p.initDNS()
	return p.dns
}

func (p *ProxyServer) resetDNS() {
	p.initDNS()
	p.dns.clear()
	p.fixedDNS.clear()
}

func (r *routedDNSResolver) clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.generation++
	clear(r.cache)
	for _, client := range r.clients {
		client.CloseIdleConnections()
	}
	clear(r.clients)
}

func validateDNSConfig(cfg Config) error {
	for _, setting := range []struct {
		name, endpoint string
		bootstrap      []string
	}{
		{"defaultDNS", cfg.DefaultDNS, cfg.DefaultDNSBootstrap},
		{"gfwDNS", cfg.GFWDNS, cfg.GFWDNSBootstrap},
		{"companyDNS", cfg.CompanyDNS, cfg.CompanyDNSBootstrap},
	} {
		if _, err := parseDNSEndpoint(setting.endpoint); err != nil {
			return fmt.Errorf("%s: %w", setting.name, err)
		}
		for _, ip := range setting.bootstrap {
			if net.ParseIP(strings.TrimSpace(ip)) == nil {
				return fmt.Errorf("%s bootstrap must contain IP addresses", setting.name)
			}
		}
	}
	return nil
}

// Empty and "system" preserve the OS's scoped/split DNS, including company VPN DNS.
func parseDNSEndpoint(value string) (*url.URL, error) {
	value = strings.TrimSpace(value)
	if value == "" || strings.EqualFold(value, "system") {
		return nil, nil
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("use system or an HTTPS DNS endpoint without credentials, query, or fragment")
	}
	if port := u.Port(); port != "" {
		if _, err := net.LookupPort("tcp", port); err != nil {
			return nil, fmt.Errorf("invalid DNS endpoint port")
		}
	}
	return u, nil
}

func newBoundDNSClient(endpoint string, bootstrap []string, info interfaceInfo) *http.Client {
	return dnsHTTPClient(endpoint, bootstrap, info, dialWithInterfaceContext)
}

func newFixedDNSClient(endpoint string, bootstrap []string, info interfaceInfo) *http.Client {
	return dnsHTTPClient(endpoint, bootstrap, info, func(ctx context.Context, address string, info interfaceInfo) (net.Conn, error) {
		host, _, err := net.SplitHostPort(address)
		if err != nil || net.ParseIP(host).To4() == nil || info.index <= 0 || net.ParseIP(info.ip).To4() == nil {
			return nil, fmt.Errorf("fixed DoH requires an interface and numeric IPv4 bootstrap address")
		}
		return newInterfaceDialer(info, 5*time.Second).DialContext(ctx, "tcp4", address)
	})
}

func dnsHTTPClient(endpoint string, bootstrap []string, info interfaceInfo, dial func(context.Context, string, interfaceInfo) (net.Conn, error)) *http.Client {
	u, _ := url.Parse(endpoint)
	transport := &http.Transport{
		// Deliberately ignore HTTP_PROXY: DNS must use this route's interface.
		Proxy: nil, ForceAttemptHTTP2: true, MaxIdleConnsPerHost: 2,
		IdleConnTimeout: 30 * time.Second, TLSHandshakeTimeout: 5 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second, DisableCompression: true,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			if !strings.EqualFold(host, u.Hostname()) {
				return nil, fmt.Errorf("unexpected DNS service host")
			}
			if len(bootstrap) == 0 {
				return dial(ctx, address, info)
			}
			var lastErr error
			for _, ip := range bootstrap {
				conn, err := dial(ctx, net.JoinHostPort(strings.TrimSpace(ip), port), info)
				if err == nil {
					return conn, nil
				}
				lastErr = err
				if ctx.Err() != nil {
					break
				}
			}
			return nil, lastErr
		},
	}
	return &http.Client{Transport: transport, Timeout: 8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (r *routedDNSResolver) lookup(ctx context.Context, host string, route outboundRoute, info interfaceInfo) (answers []string, lookupErr error) {
	started := time.Now()
	cached := false
	source := "System"
	if v := strings.TrimSpace(route.dns); v != "" && !strings.EqualFold(v, "system") {
		source = "Configured DoH"
		if scope, ok := ctx.Value(dnsScopeKey{}).(dnsScope); ok && scope.source == "Supplemental DoH" && len(route.bootstrap) == 1 {
			source = "Supplemental DoH · " + route.bootstrap[0]
		}
	}
	defer func() { noteDNS(ctx, started, source, answers, lookupErr, cached) }()
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	u, err := parseDNSEndpoint(route.dns)
	if err != nil {
		return nil, err
	}
	if r.fixed {
		if err := validateFixedDoH(route.dns, route.bootstrap); err != nil {
			return nil, err
		}
	}
	if u == nil {
		addresses, err := r.systemLookup(ctx, host)
		if err != nil {
			return nil, err
		}
		ips := make([]string, 0, len(addresses))
		for _, addr := range addresses {
			if info.ip == "" || net.ParseIP(info.ip).To4() == nil || addr.IP.To4() != nil {
				ips = append(ips, addr.IP.String())
			}
		}
		if len(ips) == 0 {
			return nil, &net.DNSError{Name: host, Err: "no address for selected interface", IsNotFound: true}
		}
		return ips, nil
	}
	binding := dnsBinding{endpoint: u.String(), bootstrap: strings.Join(route.bootstrap, ","), info: info}
	key := dnsCacheKey{binding: binding, host: host}
	r.mu.Lock()
	if entry, ok := r.cache[key]; ok && r.now().Before(entry.expires) {
		cached = true
		ips := append([]string(nil), entry.ips...)
		r.mu.Unlock()
		return ips, nil
	}
	generation := r.generation
	r.mu.Unlock()
	ips, ttl, err := r.resolveDoH(ctx, host, binding, route.bootstrap)
	if err != nil {
		return nil, err
	}
	if ttl > 0 {
		r.mu.Lock()
		if generation == r.generation {
			if len(r.cache) >= maxDNSCacheEntries {
				for old, entry := range r.cache {
					if !r.now().Before(entry.expires) {
						delete(r.cache, old)
					}
				}
				if len(r.cache) >= maxDNSCacheEntries {
					for old := range r.cache {
						delete(r.cache, old)
						break
					}
				}
			}
			scope, _ := ctx.Value(dnsScopeKey{}).(dnsScope)
			iface := scope.route
			if iface == "" {
				iface = route.iface
			}
			kind, _, _ := strings.Cut(source, " · ")
			r.cache[key] = dnsCacheEntry{iface: iface, source: kind + " · " + u.Host, ips: append([]string(nil), ips...), expires: r.now().Add(ttl)}
		}
		r.mu.Unlock()
	}
	return ips, nil
}

func (r *routedDNSResolver) clientFor(binding dnsBinding, bootstrap []string) *http.Client {
	r.mu.Lock()
	defer r.mu.Unlock()
	client := r.clients[binding]
	if client == nil {
		if len(r.clients) >= 16 {
			for _, old := range r.clients {
				old.CloseIdleConnections()
			}
			clear(r.clients)
		}
		client = r.newClient(binding.endpoint, bootstrap, binding.info)
		r.clients[binding] = client
	}
	return client
}

// Keep the answer cache scoped to the full configuration. Fixed-interface
// queries use independent connection pools for each Bootstrap IP.
func (r *routedDNSResolver) resolveDoH(ctx context.Context, host string, binding dnsBinding, bootstrap []string) ([]string, time.Duration, error) {
	if !r.fixed {
		return resolveDoHChain(ctx, r.clientFor(binding, bootstrap), binding.endpoint, host)
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	results := make(chan dnsAnswer, len(bootstrap))
	seen := make(map[string]bool)
	for _, raw := range bootstrap {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		ip := net.ParseIP(strings.TrimSpace(raw)).String()
		if seen[ip] {
			continue
		}
		seen[ip] = true
		binding.bootstrap = ip
		client := r.clientFor(binding, []string{ip})
		endpoint := binding.endpoint
		go func() {
			ips, ttl, err := resolveDoHChain(ctx, client, endpoint, host)
			if err != nil {
				err = fmt.Errorf("DoH %s: %w", ip, err)
			}
			results <- dnsAnswer{ips: ips, ttl: ttl, err: err}
		}()
	}
	return collectDNSAnswers(ctx, results, len(seen), nil)
}

func resolveDoHChain(ctx context.Context, client *http.Client, endpoint, host string) ([]string, time.Duration, error) {
	current := host
	visited := make(map[string]bool)
	ttl := 5 * time.Minute
	var ips []string
	var err error
	for hop := 0; hop < 8; hop++ {
		if visited[current] {
			return nil, 0, fmt.Errorf("DNS CNAME loop for %s", host)
		}
		visited[current] = true
		var next string
		var answerTTL time.Duration
		ips, next, answerTTL, err = lookupDoH(ctx, client, endpoint, current)
		if err != nil {
			return nil, 0, err
		}
		if answerTTL < ttl {
			ttl = answerTTL
		}
		if len(ips) > 0 {
			break
		}
		current = next
	}
	if len(ips) == 0 {
		return nil, 0, fmt.Errorf("DNS CNAME limit exceeded for %s", host)
	}
	return ips, ttl, nil
}

func lookupDoH(ctx context.Context, client *http.Client, endpoint, host string) ([]string, string, time.Duration, error) {
	name, err := dnsmessage.NewName(host + ".")
	if err != nil {
		return nil, "", 0, err
	}
	question := dnsmessage.Question{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}
	query := dnsmessage.Message{Header: dnsmessage.Header{RecursionDesired: true}, Questions: []dnsmessage.Question{question}}
	wire, err := query.Pack()
	if err != nil {
		return nil, "", 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(wire))
	if err != nil {
		return nil, "", 0, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", 0, fmt.Errorf("DNS service returned HTTP %d", resp.StatusCode)
	}
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "application/dns-message" {
		return nil, "", 0, fmt.Errorf("DNS service returned an invalid content type")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 65536))
	if err != nil {
		return nil, "", 0, err
	}
	if len(body) > 65535 {
		return nil, "", 0, fmt.Errorf("DNS response too large")
	}
	var answer dnsmessage.Message
	if err := answer.Unpack(body); err != nil {
		return nil, "", 0, fmt.Errorf("invalid DNS response: %w", err)
	}
	if !answer.Response || answer.ID != query.ID || answer.OpCode != 0 || answer.Truncated || len(answer.Questions) != 1 || answer.Questions[0] != question {
		return nil, "", 0, fmt.Errorf("DNS response does not match query for %s", host)
	}
	if answer.RCode != dnsmessage.RCodeSuccess {
		return nil, "", 0, &net.DNSError{Name: host, Err: answer.RCode.String(), IsNotFound: answer.RCode == dnsmessage.RCodeNameError}
	}
	current := strings.ToLower(name.String())
	ttl := 5 * time.Minute
	seen := make(map[string]bool)
	for hop := 0; hop < 8; hop++ {
		if seen[current] {
			return nil, "", 0, fmt.Errorf("DNS CNAME loop for %s", host)
		}
		seen[current] = true
		var ips []string
		var next string
		for _, resource := range answer.Answers {
			if resource.Header.Class != dnsmessage.ClassINET || !strings.EqualFold(resource.Header.Name.String(), current) {
				continue
			}
			switch data := resource.Body.(type) {
			case *dnsmessage.AResource:
				ips = append(ips, net.IP(data.A[:]).String())
			case *dnsmessage.CNAMEResource:
				next = strings.ToLower(data.CNAME.String())
			default:
				continue
			}
			if duration := time.Duration(resource.Header.TTL) * time.Second; duration < ttl {
				ttl = duration
			}
		}
		if len(ips) > 0 {
			return ips, "", ttl, nil
		}
		if next == "" {
			if current != strings.ToLower(name.String()) {
				return nil, strings.TrimSuffix(current, "."), ttl, nil
			}
			return nil, "", 0, &net.DNSError{Name: host, Err: "no IPv4 address", IsNotFound: true}
		}
		current = next
	}
	return nil, "", 0, fmt.Errorf("DNS CNAME limit exceeded for %s", host)
}
