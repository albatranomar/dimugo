package publicnet

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestOnlyPublic(t *testing.T) {
	for address, want := range map[string]bool{
		"142.250.74.78:443":           true,
		"[2a00:1450:4001::1]:443":     true,
		"127.0.0.1:80":                false,
		"0.0.0.0:80":                  false,
		"10.0.0.1:80":                 false,
		"172.17.0.1:80":               false,
		"192.168.1.1:80":              false,
		"100.100.100.200:80":          false, // Tailscale, and a cloud's metadata
		"169.254.169.254:80":          false, // most clouds' metadata
		"[::1]:80":                    false,
		"[fe80::1]:80":                false,
		"[fd00::1]:80":                false,
		"[::ffff:192.168.1.1]:80":     false,
		"[::ffff:169.254.169.254]:80": false,
	} {
		if err := onlyPublic("", address, nil); (err == nil) != want {
			t.Errorf("%s: got %v", address, err)
		}
	}
}

func servers(t *testing.T) (plain, secure *httptest.Server) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, "secret")
	})
	plain, secure = httptest.NewServer(h), httptest.NewTLSServer(h)
	t.Cleanup(plain.Close)
	t.Cleanup(secure.Close)
	return plain, secure
}

// through returns a client that trusts secure and uses the proxy at address.
func through(t *testing.T, secure *httptest.Server, address string) *http.Client {
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	transport := secure.Client().Transport.(*http.Transport).Clone()
	transport.Proxy = http.ProxyURL(u)
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport}
}

func TestProxyPassesDataThrough(t *testing.T) {
	plain, secure := servers(t)
	proxy := httptest.NewServer(newProxy((&net.Dialer{}).DialContext, slog.New(slog.DiscardHandler)))
	defer proxy.Close()
	client := through(t, secure, proxy.URL)
	for _, link := range []string{plain.URL, plain.URL + "/redirect", secure.URL, secure.URL + "/redirect"} {
		res, err := client.Get(link)
		if err != nil {
			t.Errorf("%s: %v", link, err)
			continue
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if string(body) != "secret" || err != nil {
			t.Errorf("%s: got %s %q, %v", link, res.Status, body, err)
		}
	}
	if res, err := http.Get(proxy.URL); err != nil || res.StatusCode != http.StatusBadRequest {
		t.Errorf("opening the proxy itself: got %v, %v", res, err)
	}
}

func TestEnvironment(t *testing.T) {
	for _, name := range proxyNames {
		t.Setenv(name, "")
		t.Setenv(strings.ToUpper(name), "")
	}
	t.Setenv("NO_PROXY", "127.0.0.1")
	t.Setenv("OTHER", "kept")
	env, err := Environment(t.Context(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(env, "OTHER=kept") || slices.Contains(env, "NO_PROXY=127.0.0.1") {
		t.Errorf("got %q", env)
	}
	i := slices.IndexFunc(env, func(v string) bool { return strings.HasPrefix(v, "http_proxy=") })
	if i < 0 {
		t.Fatalf("no proxy in %q", env)
	}
	plain, secure := servers(t)
	client := through(t, secure, strings.TrimPrefix(env[i], "http_proxy="))
	if res, err := client.Get(plain.URL); err != nil || res.StatusCode != http.StatusBadGateway {
		t.Errorf("a private address gave %v, %v", res, err)
	}
	if res, err := client.Get(secure.URL); err == nil {
		t.Errorf("a private address gave %v", res.Status)
	}
	if _, err := (&http.Client{Transport: Transport()}).Get(plain.URL); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Errorf("Transport: a private address gave %v", err)
	}

	t.Setenv("HTTPS_PROXY", "http://proxy.example")
	env, err = Environment(t.Context(), slog.New(slog.DiscardHandler))
	// Windows ignores the case of names, and keeps the first spelling it saw.
	own := func(v string) bool { return strings.EqualFold(v, "HTTPS_PROXY=http://proxy.example") }
	if err != nil || !slices.ContainsFunc(env, own) {
		t.Errorf("the user's own proxy is gone: %v", err)
	}
}
