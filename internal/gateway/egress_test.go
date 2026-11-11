package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"
)

func proxyClient(t *testing.T, proxyURL, token string, base *http.Client) *http.Client {
	t.Helper()
	u, _ := url.Parse(proxyURL)
	if token != "" {
		u.User = url.UserPassword("session", token)
	}
	tr := &http.Transport{Proxy: http.ProxyURL(u)}
	if base != nil { // trust the TLS test server's certificate
		tr.TLSClientConfig = base.Transport.(*http.Transport).TLSClientConfig
	}
	return &http.Client{Transport: tr}
}

func TestEgressAllowList(t *testing.T) {
	https := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("tls ok")) }))
	defer https.Close()
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" {
			t.Error("session token leaked to the destination")
		}
		w.Write([]byte("plain ok"))
	}))
	defer plain.Close()

	store := NewStore()
	allowed, _ := store.Create(SessionConfig{ID: "a", AllowedHosts: []string{"127.0.0.1"}})
	denied, _ := store.Create(SessionConfig{ID: "b", AllowedHosts: []string{"example.com"}})
	proxy := httptest.NewServer(&Egress{Store: store, AllowPrivate: true})
	defer proxy.Close()

	get := func(c *http.Client, target string) (string, error) {
		resp, err := c.Get(target)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			return "", &url.Error{Op: "GET", URL: target, Err: http.ErrAbortHandler}
		}
		return string(b), nil
	}

	if body, err := get(proxyClient(t, proxy.URL, allowed, https.Client()), https.URL); err != nil || body != "tls ok" {
		t.Fatalf("allowed HTTPS via CONNECT = %q, %v", body, err)
	}
	if body, err := get(proxyClient(t, proxy.URL, allowed, nil), plain.URL); err != nil || body != "plain ok" {
		t.Fatalf("allowed plain HTTP = %q, %v", body, err)
	}
	if _, err := get(proxyClient(t, proxy.URL, denied, https.Client()), https.URL); err == nil {
		t.Fatal("HTTPS to a host off the allow-list succeeded")
	}
	if _, err := get(proxyClient(t, proxy.URL, denied, nil), plain.URL); err == nil {
		t.Fatal("plain HTTP to a host off the allow-list succeeded")
	}
	if _, err := get(proxyClient(t, proxy.URL, "", https.Client()), https.URL); err == nil {
		t.Fatal("request without a session token succeeded")
	}
}

// Even an allow-listed name must not reach loopback, private or metadata
// addresses when the public-address check is on (the production setting).
func TestEgressBlocksInternalAddresses(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("reached")) }))
	defer plain.Close()

	store := NewStore()
	token, _ := store.Create(SessionConfig{ID: "a", AllowedHosts: []string{"127.0.0.1", "localhost"}})
	// Ports other than 80/443 are refused first, so reach the dial check directly too.
	e := &Egress{Store: store}
	if _, err := e.dialer().Dial("tcp", plain.Listener.Addr().String()); err == nil {
		t.Fatal("dial to loopback succeeded with the public-address check on")
	}

	proxy := httptest.NewServer(e)
	defer proxy.Close()
	resp, err := proxyClient(t, proxy.URL, token, nil).Get(plain.URL)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Fatal("proxy reached a loopback server in production mode")
		}
	}

	for addr, want := range map[string]bool{
		"8.8.8.8": true, "169.254.169.254": false, "10.0.0.5": false, "192.168.1.1": false,
		"172.16.0.1": false, "127.0.0.1": false, "100.64.0.1": false, "::1": false,
		"fd00::1": false, "::ffff:10.0.0.1": false, "0.0.0.0": false,
	} {
		if got := publicAddr(netip.MustParseAddr(addr)); got != want {
			t.Errorf("publicAddr(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestHostAllowed(t *testing.T) {
	allow := []string{"pypi.org", ".npmjs.org"}
	for host, want := range map[string]bool{
		"pypi.org": true, "PyPI.org.": true, "registry.npmjs.org": true,
		"npmjs.org": false, "evilpypi.org": false, "pypi.org.evil.com": false, "evilnpmjs.org": false,
	} {
		if got := hostAllowed(allow, host); got != want {
			t.Errorf("hostAllowed(%q) = %v, want %v", host, got, want)
		}
	}
}
