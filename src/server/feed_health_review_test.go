package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Broken feeds are listed by title ignoring case, as the view's
// localeCompare orders them, so both name them in the same order.
func TestMCPFeedHealthBrokenOrderIgnoresCase(t *testing.T) {
	srv, db, _ := healthMCPServer(t)
	for _, title := range []string{"Zebra", "apple", "Mango"} {
		f := db.CreateFeed(title, "", "", "http://test/"+title, nil)
		db.SetFeedError(f.Id, errors.New("down"))
	}
	text, isErr := callTextResult(t, srv, "feed_health", `{}`)
	if isErr {
		t.Fatalf("feed_health errored: %s", text)
	}
	a, m, z := strings.Index(text, "apple —"), strings.Index(text, "Mango —"), strings.Index(text, "Zebra —")
	if a < 0 || m < 0 || z < 0 || !(a < m && m < z) {
		t.Errorf("broken feeds not in title order ignoring case:\n%s", text)
	}
}

// A failed health query is an error, not a library where every feed is
// earning its place.
func TestFeedHealthQueryFailureIsAnError(t *testing.T) {
	srv, db, raw := healthMCPServer(t)
	feed := db.CreateFeed("Feed", "", "", "http://test/feed", nil)
	db.SetFeedError(feed.Id, errors.New("down"))
	// break the health query (and only it): the column it reads is gone
	if _, err := raw.Exec(`alter table items rename column date_opened to date_opened_gone`); err != nil {
		t.Fatal(err)
	}

	text, isErr := callTextResult(t, srv, "feed_health", `{}`)
	if !isErr || strings.Contains(text, "earning its place") || strings.Contains(text, "No broken") {
		t.Errorf("MCP on a failed query: isErr=%v text=%q", isErr, text)
	}

	rec := httptest.NewRecorder()
	srv.handler().ServeHTTP(rec, httptest.NewRequest("GET", "/api/feeds/health", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("GET /api/feeds/health on a failed query: %d %s, want 500", rec.Code, rec.Body.String())
	}
}
