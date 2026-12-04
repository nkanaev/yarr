package ext

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fake struct {
	runs atomic.Int32
	fn   func(ctx context.Context, n int32) error
}

func (f *fake) Name() string { return "fake" }
func (f *fake) Run(ctx context.Context) error {
	return f.fn(ctx, f.runs.Add(1))
}

func reset() { services = nil }

func TestRestartsAfterErrorAndPanicThenStops(t *testing.T) {
	reset()
	defer reset()
	f := &fake{fn: func(ctx context.Context, n int32) error {
		switch n {
		case 1:
			return errors.New("boom")
		case 2:
			panic("oops")
		}
		<-ctx.Done()
		return nil
	}}
	Register(f)

	ctx, cancel := context.WithCancel(context.Background())
	wait := Start(ctx)
	deadline := time.Now().Add(10 * time.Second)
	for f.runs.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if f.runs.Load() < 3 {
		t.Fatalf("service restarted %d times, want >= 3 runs", f.runs.Load())
	}
	cancel()
	done := make(chan struct{})
	go func() { wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("wait did not return after cancel")
	}
}

func TestIsPublic(t *testing.T) {
	pub := []string{"/lite/", "/img"}
	for rel, want := range map[string]bool{
		"/lite/tg/x":     true,
		"/lite/":         true,
		"/img":           true,
		"/img/":          false, // exact path only
		"/imgx":          false,
		"/liteX":         false,
		"/rss/tg/x":      false,
		"/lite/../rss/x": false,
		"/lite//a/../b":  false,
		"":               false,
	} {
		if got := isPublic(rel, pub); got != want {
			t.Errorf("isPublic(%q) = %v, want %v", rel, got, want)
		}
	}
}

func TestGuardRequestLog(t *testing.T) {
	var buf strings.Builder
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	logRequests = true
	defer func() { logRequests = false }()

	h := Guard("/ext/x/", "", []string{"/pub"}, func(*http.Request) bool { return false },
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("hello")) }))
	for _, p := range []string{"/ext/x/pub", "/ext/x/secret"} {
		req := httptest.NewRequest("GET", p, nil)
		req.Header.Set("User-Agent", "TestAgent/1")
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	out := buf.String()
	for _, want := range []string{`GET /ext/x/pub -> 200 (public, 5B) ua="TestAgent/1"`, `GET /ext/x/secret -> 401 (denied, 0B)`} {
		if !strings.Contains(out, want) {
			t.Errorf("log missing %q in:\n%s", want, out)
		}
	}
}
