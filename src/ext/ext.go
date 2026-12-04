// Package ext lets optional background services run inside the yarr process
// as supervised goroutines. A service is anything with Name and Run; it need
// not import this package (Go interfaces are implicit), and yarr's core never
// depends on any particular service: they are wired in by files under
// cmd/yarr behind build tags.
package ext

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Service is a long-running background component. Run must block until ctx is
// cancelled (returning nil) or it fails (returning an error).
type Service interface {
	Name() string
	Run(ctx context.Context) error
}

// HTTPService is an optional interface: a Service that also serves HTTP
// under yarr's own listener. Prefix is a path such as "/ext/tg2rss/" (leading
// and trailing slash). The handler sees paths with the prefix stripped, and a
// request header X-Forwarded-Prefix carries the full external prefix
// (including yarr's -base path) so it can build absolute links.
type HTTPService interface {
	Service
	Mount() (prefix string, h http.Handler)
}

const (
	// TokenHeader carries the per-process token that lets yarr's own crawler
	// reach a mounted service without a login cookie.
	TokenHeader = "X-Yarr-Ext-Token"
	// PrefixHeader tells a mounted handler its external path prefix.
	PrefixHeader = "X-Forwarded-Prefix"
)

var (
	mu       sync.Mutex
	services []Service

	tokenOnce sync.Once
	token     string
)

// Token returns a random per-process secret. It never leaves the process
// except in the header yarr's own HTTP client adds to loopback requests.
func Token() string {
	tokenOnce.Do(func() {
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			panic(err)
		}
		token = hex.EncodeToString(b)
	})
	return token
}

// HTTPServices lists registered services that implement HTTPService.
func HTTPServices() []HTTPService {
	mu.Lock()
	defer mu.Unlock()
	var out []HTTPService
	for _, s := range services {
		if h, ok := s.(HTTPService); ok {
			out = append(out, h)
		}
	}
	return out
}

// Guard wraps a mounted service handler. basePath is yarr's -base value. A
// request passes if it carries the process token (yarr's own crawler) or if
// authed accepts it (nil authed means yarr runs without login: allow all).
// The token header is never forwarded to the service.
func Guard(prefix, basePath string, authed func(*http.Request) bool, h http.Handler) http.Handler {
	h = http.StripPrefix(strings.TrimSuffix(prefix, "/"), h)
	ext := strings.TrimSuffix(basePath, "/") + strings.TrimSuffix(prefix, "/")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get(TokenHeader)
		viaToken := got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(Token())) == 1
		if !viaToken && authed != nil && !authed(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		r2 := r.Clone(r.Context())
		r2.Header.Del(TokenHeader)
		r2.Header.Set(PrefixHeader, ext)
		h.ServeHTTP(w, r2)
	})
}

// InternalAuth is a client middleware: on requests to a loopback host whose
// path starts with one of the mounted prefixes (under basePath) it adds the
// process token. Everything else passes untouched, so the token is never
// sent to a remote host.
func InternalAuth(basePath string) func(http.RoundTripper) http.RoundTripper {
	return func(next http.RoundTripper) http.RoundTripper {
		return roundTripper(func(r *http.Request) (*http.Response, error) {
			if isLoopback(r.URL.Hostname()) && hasMount(r.URL.Path, basePath) {
				r = r.Clone(r.Context())
				r.Header.Set(TokenHeader, Token())
			}
			return next.RoundTrip(r)
		})
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func hasMount(path, basePath string) bool {
	basePath = strings.TrimSuffix(basePath, "/")
	for _, s := range HTTPServices() {
		prefix, _ := s.Mount()
		if strings.HasPrefix(path, basePath+prefix) {
			return true
		}
	}
	return false
}

// Register adds a service to be started by Start. Call it from init().
func Register(s Service) {
	mu.Lock()
	defer mu.Unlock()
	services = append(services, s)
}

// Start launches every registered service in its own goroutine and returns
// immediately. The returned function cancels nothing by itself: cancel ctx to
// stop the services, then call wait to block until they have all returned.
// A failing or panicking service is logged and restarted with backoff; it can
// never take yarr down.
func Start(ctx context.Context) (wait func()) {
	mu.Lock()
	list := append([]Service(nil), services...)
	mu.Unlock()

	var wg sync.WaitGroup
	for _, s := range list {
		wg.Add(1)
		go func(s Service) {
			defer wg.Done()
			supervise(ctx, s)
		}(s)
	}
	return wg.Wait
}

const (
	minBackoff = time.Second
	maxBackoff = time.Minute
)

func supervise(ctx context.Context, s Service) {
	backoff := minBackoff
	for ctx.Err() == nil {
		started := time.Now()
		log.Printf("ext: starting %s", s.Name())
		err := runSafe(ctx, s)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > 5*time.Minute {
			backoff = minBackoff // it ran fine for a while; reset
		}
		log.Printf("ext: %s stopped (%v), restarting in %s", s.Name(), err, backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff *= 2; backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

func runSafe(ctx context.Context, s Service) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return s.Run(ctx)
}
