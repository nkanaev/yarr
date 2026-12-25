package worker

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nkanaev/yarr/src/client"
	"github.com/nkanaev/yarr/src/storage"
	"github.com/nkanaev/yarr/src/storage/model"
)

type recordingStorage struct {
	storage.Storage
	failures atomic.Int32
}

func (s *recordingStorage) CreateItems(items []model.Item) bool {
	ok := s.Storage.CreateItems(items)
	if !ok {
		s.failures.Add(1)
	}
	return ok
}

func TestSQLiteRefreshETags(t *testing.T) {
	if os.Getenv("YARR_STRESS") != "1" {
		t.Skip("set YARR_STRESS=1 to run the concurrent feed refresh reproducer")
	}
	const feeds, items = 100, 20
	const etag = `"v1"`
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/feed/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			hits.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/rss+xml")
		fmt.Fprint(w, `<rss version="2.0"><channel><title>Test</title><link>https://example.org/</link><description>Test</description>`)
		for i := range items {
			url := fmt.Sprintf("https://example.org%s/%d", r.URL.Path, i)
			fmt.Fprintf(w, "<item><title>%[1]s</title><link>%[1]s</link><guid>%[1]s</guid></item>", url)
		}
		fmt.Fprint(w, "</channel></rss>")
	}))
	defer srv.Close()

	store, err := storage.New(filepath.Join(t.TempDir(), "yarr.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	db := &recordingStorage{Storage: store}
	for i := range feeds {
		url := fmt.Sprintf("%s/feed/%d", srv.URL, i)
		if db.CreateFeed(model.CreateFeedParams{FeedLink: url, Title: url}) == nil {
			t.Fatalf("failed to create feed %d", i)
		}
	}
	c := srv.Client()
	c.Transport = client.ConditionalRequests(NewFeedStateStore(db))(c.Transport)
	c.Timeout = 10 * time.Second
	w := NewWorker(db, c)
	for pass := 1; pass <= 3; pass++ {
		hits.Store(0)
		w.RefreshFeeds()
		deadline := time.Now().Add(time.Minute)
		for w.FeedsPending() != 0 {
			if time.Now().After(deadline) {
				t.Fatalf("refresh %d timed out", pass)
			}
			time.Sleep(time.Millisecond)
		}
		n := db.CountItems()
		t.Logf("pass=%d rows=%d want=%d 304s=%d cumulative_failed_batches=%d",
			pass, n, feeds*items, hits.Load(), db.failures.Load())
		if n != feeds*items || db.failures.Load() != 0 {
			t.Errorf("refresh %d: missing items or failed writes", pass)
		}
		if pass > 1 && hits.Load() == 0 {
			t.Errorf("refresh %d: no conditional requests returned 304", pass)
		}
	}
}
