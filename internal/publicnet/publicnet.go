// Package publicnet connects to the internet, but never to the private network
// the bot runs in. People can make the bot open links, and a link, or a
// redirect or playlist behind it, may point at a router or another home device.
package publicnet

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"
)

// shared is the range of carrier networks, which VPNs such as Tailscale use too.
var shared = netip.MustParsePrefix("100.64.0.0/10")

// The address is checked when connecting, so a name can't pass a check first
// and point somewhere else later.
var dialer = &net.Dialer{Timeout: 10 * time.Second, Control: onlyPublic}

func onlyPublic(_, address string, _ syscall.RawConn) error {
	addr, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	if ip := addr.Addr().Unmap(); !ip.IsGlobalUnicast() || ip.IsPrivate() || shared.Contains(ip) {
		return fmt.Errorf("refusing to connect to the private address %s", ip)
	}
	return nil
}

// Transport returns an HTTP transport that only reaches public addresses. If
// the environment names a proxy, it uses that, and the proxy decides.
func Transport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	if !environmentHasProxy() {
		t.DialContext = dialer.DialContext
	}
	return t
}

var proxyNames = []string{"http_proxy", "https_proxy", "all_proxy"}

func environmentHasProxy() bool {
	return slices.ContainsFunc(proxyNames, func(name string) bool {
		return os.Getenv(name) != "" || os.Getenv(strings.ToUpper(name)) != ""
	})
}

// Environment starts a proxy that only reaches public addresses, until ctx is
// done, and returns an environment that makes other programs use it. It
// returns the current environment if that already names a proxy.
func Environment(ctx context.Context, log *slog.Logger) ([]string, error) {
	if environmentHasProxy() {
		log.Warn("using the proxy from the environment, which must keep links away from your private network itself")
		return os.Environ(), nil
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("starting the proxy for yt-dlp and ffmpeg: %w", err)
	}
	server := &http.Server{Handler: newProxy(dialer.DialContext, log), ReadHeaderTimeout: 10 * time.Second}
	context.AfterFunc(ctx, func() { server.Close() })
	go func() {
		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			log.Error("the proxy for yt-dlp and ffmpeg stopped", "err", err)
		}
	}()
	return withProxy(os.Environ(), "http://"+listener.Addr().String()), nil
}

// withProxy returns env with url as its proxy for everything.
func withProxy(env []string, url string) []string {
	env = slices.DeleteFunc(slices.Clone(env), func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		name = strings.ToLower(name)
		return name == "no_proxy" || slices.Contains(proxyNames, name)
	})
	for _, name := range proxyNames {
		env = append(env, name+"="+url)
	}
	return env
}

type dialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// newProxy returns an HTTP proxy that connects with dial. Every failure looks
// the same to the client, so it doesn't reveal what exists.
func newProxy(dial dialFunc, log *slog.Logger) http.Handler {
	fail := func(w http.ResponseWriter, r *http.Request, err error) {
		log.Debug("could not connect", "host", r.Host, "err", err)
		w.WriteHeader(http.StatusBadGateway)
	}
	plain := &httputil.ReverseProxy{
		Rewrite:      func(*httputil.ProxyRequest) {}, // the request already names its target
		Transport:    &http.Transport{DialContext: dial, IdleConnTimeout: time.Minute},
		ErrorHandler: fail,
		ErrorLog:     slog.NewLogLogger(log.Handler(), slog.LevelDebug),
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodConnect:
			conn, err := dial(r.Context(), "tcp", r.Host)
			if err != nil {
				fail(w, r, err)
				return
			}
			tunnel(w, conn)
		case r.URL.Host != "":
			plain.ServeHTTP(w, r)
		default:
			http.Error(w, "this is a proxy", http.StatusBadRequest)
		}
	})
}

// tunnel passes data both ways between the client of w and server until either
// side is done.
func tunnel(w http.ResponseWriter, server net.Conn) {
	defer server.Close()
	client, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer client.Close()
	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(server, buffered); done <- struct{}{} }()
	go func() { _, _ = io.Copy(client, server); done <- struct{}{} }()
	<-done
}
