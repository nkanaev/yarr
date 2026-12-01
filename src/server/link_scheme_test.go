package server

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// Changing a feed link to something yarr can't fetch (javascript:, data:)
// is refused, and the client hears so instead of a silent 200.
func TestFeedLinkUpdateRefusesUnsafeScheme(t *testing.T) {
	srv, db, item := feedHealthServer(t)
	path := "/api/feeds/" + strconv.FormatInt(item.FeedId, 10)

	rec := httptest.NewRecorder()
	srv.handler().ServeHTTP(rec, httptest.NewRequest("PUT", path, strings.NewReader(`{"feed_link":"javascript:alert(1)"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("javascript: feed link: got %d, want 400", rec.Code)
	}
	if got := db.GetFeed(item.FeedId).FeedLink; got != "https://ex.com/feed" {
		t.Errorf("feed link changed to %q", got)
	}

	rec = httptest.NewRecorder()
	srv.handler().ServeHTTP(rec, httptest.NewRequest("PUT", path, strings.NewReader(`{"feed_link":"https://ex.com/atom"}`)))
	if rec.Code != http.StatusOK {
		t.Errorf("https feed link: got %d, want 200", rec.Code)
	}
}
