package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

const lmodFixture = "Wed, 04 Mar 2026 05:06:07 GMT"

type memoryStateStore struct {
	state  State
	getErr error
	gets   int
}

func (s *memoryStateStore) Get(ctx context.Context) (State, error) {
	s.gets++
	return s.state, s.getErr
}

func validatorHeader(etag, lastModified string) http.Header {
	header := http.Header{}
	if etag != "" {
		header.Set("Etag", etag)
	}
	if lastModified != "" {
		header.Set("Last-Modified", lastModified)
	}
	return header
}

// roundTrip runs one request through the middleware chain and reports the
// request the innermost round tripper saw.
func roundTrip(t *testing.T, middleware Middleware, req *http.Request) *http.Request {
	t.Helper()
	var seen *http.Request
	capture := stubRoundTripper(func(r *http.Request) (*http.Response, error) {
		seen = r
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
	})
	res, err := middleware(capture).RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if seen == nil {
		t.Fatal("inner round tripper was not reached")
	}
	return seen
}

func TestUserAgentSetsAndOverwritesHeader(t *testing.T) {
	var seen string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("User-Agent")
	}))
	defer server.Close()

	client := NewBuilder().Middleware(UserAgent("Yarr/2.0")).Build()

	get(t, client, server.URL)
	if seen != "Yarr/2.0" {
		t.Errorf("User-Agent = %q; want %q", seen, "Yarr/2.0")
	}
}

func TestConditionalRequestsPreservesHeadersOnStoreGetError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/feed", http.StatusFound)
			return
		}
		w.Header().Set("ETag", `"v2"`)
		w.Header().Set("Last-Modified", lmodFixture)
	}))
	defer srv.Close()

	c := srv.Client()
	store := &memoryStateStore{getErr: errors.New("store unavailable")}
	c.Transport = ConditionalRequests(store)(c.Transport)
	for _, path := range []string{"/feed", "/redirect"} {
		res, err := c.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.Header.Get("ETag") != `"v2"` || res.Header.Get("Last-Modified") != lmodFixture {
			t.Errorf("%s: unexpected response headers: %v", path, res.Header)
		}
		if got := ResponseState(res); got != nil {
			t.Errorf("%s: state after read failure = %+v; want nil", path, got)
		}
	}

	store.getErr = nil
	res, err := c.Get(srv.URL + "/redirect")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	want := State{ETag: `"v2"`, LastModified: lmodFixture}
	if got := ResponseState(res); got == nil || *got != want {
		t.Errorf("state after retry = %+v; want %+v", got, want)
	}
}

func TestConditionalRequestsReadsFromStore(t *testing.T) {
	store := &memoryStateStore{state: State{ETag: "abc"}}

	req, _ := http.NewRequest(http.MethodGet, "http://example.com/", nil)
	roundTrip(t, ConditionalRequests(store), req)

	if store.gets != 1 {
		t.Errorf("gets = %d; want 1", store.gets)
	}
}

func TestConditionalRequestsPassesHeaders(t *testing.T) {
	store := &memoryStateStore{state: State{ETag: "abc", LastModified: lmodFixture}}
	req, _ := http.NewRequest(http.MethodGet, "http://example.com/", nil)
	seen := roundTrip(t, ConditionalRequests(store), req)
	if got := seen.Header.Get("If-None-Match"); got != "abc" {
		t.Errorf("If-None-Match = %q; want %q", got, "abc")
	}
	if got, want := seen.Header.Get("If-Modified-Since"), lmodFixture; got != want {
		t.Errorf("If-Modified-Since = %q; want %q", got, want)
	}
	if req.Header.Get("If-None-Match") != "" || req.Header.Get("If-Modified-Since") != "" {
		t.Error("original request was mutated; want it left unmodified")
	}
}

func TestResponseState(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusOK, Header: validatorHeader("abc", lmodFixture)}
	want := State{ETag: "abc", LastModified: lmodFixture}
	if got := ResponseState(resp); got == nil || *got != want {
		t.Errorf("state = %+v; want %+v", got, want)
	}
	resp.StatusCode = http.StatusNotModified
	if got := ResponseState(resp); got != nil {
		t.Errorf("state on 304 = %+v; want nil", got)
	}
	if got := ResponseState(&http.Response{StatusCode: http.StatusOK}); got != nil {
		t.Errorf("state without validators = %+v; want nil", got)
	}
}

func TestConditionalRequestsContinuesOnStoreGetError(t *testing.T) {
	store := &memoryStateStore{
		state:  State{ETag: "abc"},
		getErr: errors.New("store unavailable"),
	}

	req, _ := http.NewRequest(http.MethodGet, "http://example.com/", nil)
	seen := roundTrip(t, ConditionalRequests(store), req)

	if got := seen.Header.Get("If-None-Match"); got != "" {
		t.Errorf("If-None-Match = %q; want empty on a store read failure", got)
	}
}
