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
	"os"
	"path"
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

// PublicPather is an optional interface for an HTTPService: it lists path
// prefixes (relative to the mount, e.g. "/lite/", "/img") that may be fetched
// with GET/HEAD without yarr's login. A prefix ending in "/" matches the whole
// subtree; any other value matches that exact path. Use it only for content
// that is safe to expose (e.g. so Fever/GReader clients can load icons).
type PublicPather interface {
	PublicPaths() []string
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

// isPublic reports whether rel (the request path relative to the mount) is
// covered by one of the public prefixes. Paths that are not already in
// cleaned form never match, so "/lite/../rss/x" cannot sneak through.
func isPublic(rel string, public []string) bool {
	if rel != path.Clean(rel) && rel != path.Clean(rel)+"/" {
		return false
	}
	for _, p := range public {
		if rel == p || (strings.HasSuffix(p, "/") && strings.HasPrefix(rel, p)) {
			return true
		}
	}
	return false
}

// logRequests enables one log line per request to a mounted service
// (env YARR_LOG_EXT=1): method, path, outcome, status, bytes, User-Agent. It is
// off by default; use it to see what a client such as a feed reader really asks for.
var logRequests = os.Getenv("YARR_LOG_EXT") == "1"

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}

func shorten(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// Guard wraps a mounted service handler. basePath is yarr's -base value. A
// request passes if it carries the process token (yarr's own crawler), if
// authed accepts it (nil authed means yarr runs without login: allow all), or
// if it is a GET/HEAD to one of the service's public paths. The token header
// is never forwarded to the service.
func Guard(prefix, basePath string, public []string, authed func(*http.Request) bool, h http.Handler) http.Handler {
	mount := strings.TrimSuffix(prefix, "/")
	h = http.StripPrefix(mount, h)
	ext := strings.TrimSuffix(basePath, "/") + mount
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get(TokenHeader)
		viaToken := got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(Token())) == 1
		readOnly := r.Method == http.MethodGet || r.Method == http.MethodHead
		isPub := readOnly && isPublic(strings.TrimPrefix(r.URL.Path, mount), public)
		outcome := "authed"
		switch {
		case viaToken:
			outcome = "token"
		case isPub:
			outcome = "public"
		case authed == nil:
			outcome = "open"
		}
		if logRequests {
			sw := &statusWriter{ResponseWriter: w}
			w = sw
			defer func() {
				log.Printf("ext: %s %s -> %d (%s, %dB) ua=%q from %s", r.Method,
					shorten(r.URL.RequestURI(), 200), sw.status, outcome, sw.bytes,
					shorten(r.UserAgent(), 80), r.RemoteAddr)
			}()
		}
		if !viaToken && !isPub && authed != nil && !authed(r) {
			outcome = "denied"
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
