package worker

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/nkanaev/yarr/src/client"
	"github.com/nkanaev/yarr/src/storage"
	"github.com/nkanaev/yarr/src/storage/model"
)

type failOnceStorage struct {
	storage.Storage
	calls int
}

func (s *failOnceStorage) CreateItems(items []model.Item) bool {
	s.calls++
	return s.calls > 1 && s.Storage.CreateItems(items)
}

func refreshFeed(t *testing.T, w *Worker, feed model.Feed) *model.FeedState {
	t.Helper()
	feed.Icon = &emptyIcon
	w.pending.Store(1)
	w.refresher([]model.Feed{feed})
	state, err := w.db.GetFeedState(feed.Id)
	if err != nil {
		t.Fatal(err)
	}
	if state == nil {
		t.Fatal("missing feed state")
	}
	return state
}

func TestRefreshCreateItemsFailure(t *testing.T) {
	const oldETag, etag = `"v1"`, `"v2"`
	const oldLmod = "Wed, 04 Mar 2026 05:06:07 GMT"
	const lmod = "Thu, 07 May 2026 08:09:10 GMT"
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", etag)
		w.Header().Set("Last-Modified", lmod)
		if r.Header.Get("If-None-Match") == etag {
			if got := r.Header.Get("If-Modified-Since"); got != lmod {
				t.Errorf("If-Modified-Since = %q; want %q", got, lmod)
			}
			hits.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if r.Header.Get("If-None-Match") != oldETag || r.Header.Get("If-Modified-Since") != oldLmod {
			t.Errorf("unexpected request headers: %v", r.Header)
		}
		w.Write([]byte(feedFixture))
	}))
	defer srv.Close()

	db := &failOnceStorage{Storage: newTestDB(t)}
	feed := db.CreateFeed(model.CreateFeedParams{FeedLink: srv.URL})
	_, err := db.UpdateFeedState(feed.Id, model.UpdateFeedStateParams{
		HTTPEtag: new(oldETag), HTTPLastModified: new(oldLmod),
	})
	if err != nil {
		t.Fatal(err)
	}
	c := srv.Client()
	c.Transport = client.ConditionalRequests(NewFeedStateStore(db))(c.Transport)
	w := NewWorker(db, c)

	state := refreshFeed(t, w, *feed)
	if state.LastError == "" || state.HTTPEtag != oldETag || state.HTTPLastModified != oldLmod {
		t.Errorf("state after failed write: %+v", state)
	}
	if n := db.CountItems(); n != 0 {
		t.Errorf("items after failed write = %d; want 0", n)
	}

	state = refreshFeed(t, w, *feed)
	if n := db.CountItems(); n != 1 {
		t.Errorf("items after retry = %d; want 1", n)
	}
	if state.LastError != "" || state.HTTPEtag != etag || state.HTTPLastModified != lmod || state.LastRefreshed.Unix() <= 0 {
		t.Errorf("state after retry: %+v", state)
	}

	after := refreshFeed(t, w, *feed)
	if hits.Load() != 1 || db.calls != 2 {
		t.Errorf("304s = %d, writes = %d; want 1 and 2", hits.Load(), db.calls)
	}
	if *after != *state {
		t.Errorf("state after 304 = %+v; want %+v", after, state)
	}
}

type unreadableFeedState struct {
	storage.Storage
}

func (s unreadableFeedState) GetFeedState(int64) (*model.FeedState, error) {
	return nil, errors.New("failed to read feed state")
}

func TestRefreshFeedStateReadFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") != "" || r.Header.Get("If-Modified-Since") != "" {
			t.Errorf("unexpected conditional request: %v", r.Header)
		}
		w.Header().Set("ETag", `"v2"`)
		w.Header().Set("Last-Modified", "Thu, 07 May 2026 08:09:10 GMT")
		w.Write([]byte(feedFixture))
	}))
	defer srv.Close()

	db := newTestDB(t)
	feed := db.CreateFeed(model.CreateFeedParams{FeedLink: srv.URL})
	_, err := db.UpdateFeedState(feed.Id, model.UpdateFeedStateParams{
		HTTPEtag:         new(`"v1"`),
		HTTPLastModified: new("Wed, 04 Mar 2026 05:06:07 GMT"),
	})
	if err != nil {
		t.Fatal(err)
	}
	before, err := db.GetFeedState(feed.Id)
	if err != nil {
		t.Fatal(err)
	}

	c := srv.Client()
	c.Transport = client.ConditionalRequests(NewFeedStateStore(unreadableFeedState{db}))(c.Transport)
	after := refreshFeed(t, NewWorker(db, c), *feed)
	if n := db.CountItems(); n != 1 {
		t.Errorf("items = %d; want 1", n)
	}
	if *after != *before {
		t.Errorf("state after read failure = %+v; want %+v", after, before)
	}
}

func TestRefreshWithoutItems(t *testing.T) {
	for _, tc := range []struct {
		name, body, etag string
		wantErr          bool
	}{
		{"parse error", "<rss>", "", true},
		{"empty feed", "<rss><channel/></rss>", `"v1"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"v1"`)
				w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			db := newTestDB(t)
			feed := db.CreateFeed(model.CreateFeedParams{FeedLink: srv.URL})
			c := srv.Client()
			c.Transport = client.ConditionalRequests(NewFeedStateStore(db))(c.Transport)
			state := refreshFeed(t, NewWorker(db, c), *feed)
			if state.HTTPEtag != tc.etag || (state.LastError != "") != tc.wantErr {
				t.Errorf("unexpected state: %+v", state)
			}
		})
	}
}
