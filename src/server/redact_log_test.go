package server

import (
	"bytes"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/nkanaev/yarr/src/storage"
)

// A feed or page URL can carry credentials, in its userinfo or its query,
// and logs are readable by every Outpost admin: none of them may reach the
// log, whichever way the fetch fails.
func TestLogsRedactURLCredentials(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)

	db, err := storage.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	h := NewServer(db, "127.0.0.1:8000").handler()

	// a server with no feed at the path, and a port nothing listens on
	notFound := httptest.NewServer(http.NotFoundHandler())
	defer notFound.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := ln.Addr().String()
	ln.Close()

	secret := func(host, path string) string {
		return "http://alice:hunter2@" + host + path + "?token=QUERYSECRET"
	}
	for _, feed := range []string{
		secret(strings.TrimPrefix(notFound.URL, "http://"), "/feed.xml"),
		secret(closed, "/feed.xml"),
	} {
		body := strings.NewReader(`{"url":"` + feed + `"}`)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/feeds", body))
	}
	for _, page := range []string{
		secret(closed, "/article"),                            // refused: internal
		secret("yarr-redact-test.invalid", "/article"),        // fetch fails
		"http://alice:hunter2@[::1/article?token=QUERYSECRET", // doesn't parse
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/page?url="+url.QueryEscape(page), nil))
	}

	logged := buf.String()
	if logged == "" {
		t.Fatal("nothing was logged; the test no longer exercises the log lines")
	}
	for _, s := range []string{"hunter2", "QUERYSECRET"} {
		if strings.Contains(logged, s) {
			t.Errorf("log contains %q:\n%s", s, logged)
		}
	}
}
