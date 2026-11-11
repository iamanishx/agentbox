package gateway

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"
)

// Egress is a forward proxy for everything that is not an LLM or git call:
// package registries, remote MCP servers, documentation sites. A sandbox uses
// it via HTTPS_PROXY=http://session:<token>@gateway:port.
//
// A request is allowed only if the host is on the session's allow-list and
// the address actually connected to is a public one.
type Egress struct {
	Store *Store
	// AllowPrivate disables the public-address check. Tests only.
	AllowPrivate bool
}

var errPrivateAddr = errors.New("destination is not a public address")

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

func publicAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsValid() && !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast() &&
		!ip.IsLinkLocalMulticast() && !ip.IsMulticast() && !ip.IsUnspecified() && !cgnat.Contains(ip)
}

func (e *Egress) dialer() *net.Dialer {
	d := &net.Dialer{Timeout: 10 * time.Second}
	if !e.AllowPrivate {
		// Checked on the address being connected to, after DNS resolution,
		// so a hostname that resolves to an internal address is refused.
		// This is what blocks 169.254.169.254 and the private network.
		d.Control = func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !publicAddr(ap.Addr()) {
				return errPrivateAddr
			}
			return nil
		}
	}
	return d
}

func hostAllowed(allowed []string, host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, a := range allowed {
		a = strings.ToLower(a)
		if a == host || (strings.HasPrefix(a, ".") && strings.HasSuffix(host, a)) {
			return true
		}
	}
	return false
}

func (e *Egress) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	sess, ok := e.Store.Lookup(proxyToken(r))
	if !ok {
		w.Header().Set("Proxy-Authenticate", `Basic realm="agentbox"`)
		http.Error(w, "proxy authentication required", http.StatusProxyAuthRequired)
		return
	}

	hostport := r.Host
	if r.Method != http.MethodConnect {
		if !r.URL.IsAbs() || r.URL.Scheme != "http" {
			http.Error(w, "not a proxy request", http.StatusBadRequest)
			return
		}
		hostport = r.URL.Host
		if r.URL.Port() == "" {
			hostport = net.JoinHostPort(r.URL.Hostname(), "80")
		}
	}
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		http.Error(w, "bad destination", http.StatusBadRequest)
		return
	}
	if !hostAllowed(sess.AllowedHosts, host) {
		http.Error(w, fmt.Sprintf("host %s is not on this session's allow-list", host), http.StatusForbidden)
		return
	}
	if !e.AllowPrivate && port != "443" && port != "80" {
		http.Error(w, "only ports 80 and 443 are allowed", http.StatusForbidden)
		return
	}

	if r.Method == http.MethodConnect {
		e.tunnel(w, r, hostport)
		return
	}
	e.forward(w, r)
}

func proxyToken(r *http.Request) string {
	auth := r.Header.Get("Proxy-Authorization")
	if auth == "" {
		return ""
	}
	// Reuse net/http's basic-auth parsing.
	probe := http.Request{Header: http.Header{"Authorization": {auth}}}
	_, pass, _ := probe.BasicAuth()
	return pass
}

func (e *Egress) tunnel(w http.ResponseWriter, r *http.Request, hostport string) {
	upstream, err := e.dialer().DialContext(r.Context(), "tcp", hostport)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, errPrivateAddr) {
			status = http.StatusForbidden
		}
		http.Error(w, err.Error(), status)
		return
	}
	defer upstream.Close()

	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "tunnelling not supported", http.StatusInternalServerError)
		return
	}
	client, buf, err := hj.Hijack()
	if err != nil {
		return
	}
	defer client.Close()
	client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))

	done := make(chan struct{}, 2)
	go func() { io.Copy(upstream, buf); done <- struct{}{} }()
	go func() { io.Copy(client, upstream); done <- struct{}{} }()
	<-done
}

func (e *Egress) forward(w http.ResponseWriter, r *http.Request) {
	out := r.Clone(r.Context())
	out.RequestURI = ""
	out.Header.Del("Proxy-Authorization")
	out.Header.Del("Proxy-Connection")

	tr := &http.Transport{DialContext: e.dialer().DialContext, DisableKeepAlives: true}
	resp, err := tr.RoundTrip(out)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, errPrivateAddr) {
			status = http.StatusForbidden
		}
		http.Error(w, err.Error(), status)
		return
	}
	defer resp.Body.Close()
	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}
