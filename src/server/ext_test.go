package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/nkanaev/yarr/src/ext"
)

var registerMounted = sync.OnceFunc(func() { ext.Register(mountedSvc{}) })

type mountedSvc struct{}

func (mountedSvc) Name() string              { return "mounted" }
func (mountedSvc) Run(context.Context) error { return nil }
func (mountedSvc) PublicPaths() []string     { return []string{"/pub/", "/img"} }
func (mountedSvc) Mount() (string, http.Handler) {
	return "/ext/test/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(r.URL.Path + "|" + r.Header.Get(ext.PrefixHeader) + "|" + r.Header.Get(ext.TokenHeader)))
	})
}

func TestMountedServiceAuth(t *testing.T) {
	registerMounted()

	do := func(s *Server, path string, hdr map[string]string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}

	t.Run("no auth configured: open, prefix stripped", func(t *testing.T) {
		rec := do(testServer(), "/ext/test/rss/tg/x", nil, nil)
		if rec.Code != 200 || rec.Body.String() != "/rss/tg/x|/ext/test|" {
			t.Fatalf("got %d %q", rec.Code, rec.Body.String())
		}
	})

	s := testServer()
	s.BasePath = "/sub"
	s.Auth = NewLocalAuthProvider("u", "p", "/sub")

	t.Run("auth configured: 401 without token or cookie", func(t *testing.T) {
		if rec := do(s, "/sub/ext/test/rss/a", nil, nil); rec.Code != 401 {
			t.Fatalf("status %d, want 401", rec.Code)
		}
	})
	t.Run("wrong token rejected", func(t *testing.T) {
		if rec := do(s, "/sub/ext/test/rss/a", map[string]string{ext.TokenHeader: "nope"}, nil); rec.Code != 401 {
			t.Fatalf("status %d, want 401", rec.Code)
		}
	})
	t.Run("process token accepted, header not forwarded, base in prefix", func(t *testing.T) {
		rec := do(s, "/sub/ext/test/rss/a", map[string]string{ext.TokenHeader: ext.Token()}, nil)
		if rec.Code != 200 || rec.Body.String() != "/rss/a|/sub/ext/test|" {
			t.Fatalf("got %d %q", rec.Code, rec.Body.String())
		}
	})
	t.Run("public paths: GET without login, nothing else", func(t *testing.T) {
		for _, c := range []struct {
			method, path string
			want         int
		}{
			{"GET", "/sub/ext/test/pub/page", 200},
			{"HEAD", "/sub/ext/test/pub/page", 200},
			{"GET", "/sub/ext/test/img", 200},
			{"GET", "/sub/ext/test/imgx", 401},      // exact match only
			{"GET", "/sub/ext/test/pubx", 401},      // "/pub/" is a subtree prefix
			{"GET", "/sub/ext/test/rss/a", 401},     // not public
			{"POST", "/sub/ext/test/pub/page", 401}, // read-only
		} {
			req := httptest.NewRequest(c.method, c.path, nil)
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Errorf("%s %s: status %d, want %d", c.method, c.path, rec.Code, c.want)
			}
		}
		// path traversal out of a public prefix must not bypass the login
		req := httptest.NewRequest("GET", "/sub/ext/test/pub/../rss/a", nil)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code == 200 {
			t.Errorf("traversal via public prefix reached the service (status 200)")
		}
	})
	t.Run("login cookie accepted", func(t *testing.T) {
		login := httptest.NewRecorder()
		s.Auth.Authenticate(login, "u", "p")
		c := login.Result().Cookies()[0]
		if rec := do(s, "/sub/ext/test/img", nil, c); rec.Code != 200 {
			t.Fatalf("status %d, want 200", rec.Code)
		}
	})
}

func TestInternalAuthOnlyLoopbackMount(t *testing.T) {
	registerMounted()
	var got string
	rt := ext.InternalAuth("/sub")(roundTripFn(func(r *http.Request) (*http.Response, error) {
		got = r.Header.Get(ext.TokenHeader)
		return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
	}))
	for _, c := range []struct {
		url  string
		want bool
	}{
		{"http://127.0.0.1:7070/sub/ext/test/rss/tg/x", true},
		{"http://localhost:7070/sub/ext/test/rss/tg/x", true},
		{"http://127.0.0.1:7070/ext/test/rss/tg/x", false}, // wrong base
		{"http://127.0.0.1:7070/sub/other", false},
		{"https://evil.example.com/sub/ext/test/rss/x", false},
	} {
		got = ""
		req, _ := http.NewRequest("GET", c.url, nil)
		rt.RoundTrip(req)
		if (got != "") != c.want {
			t.Errorf("%s: token sent = %v, want %v", c.url, got != "", c.want)
		}
	}
}

type roundTripFn func(*http.Request) (*http.Response, error)

func (f roundTripFn) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
