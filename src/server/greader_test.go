package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nkanaev/yarr/src/storage"
	"github.com/nkanaev/yarr/src/storage/model"
)

var testIcon = model.Icon("\x89PNG\r\n\x1a\nfake")

type grTestStorage struct {
	storage.Storage
	items      map[int64]*model.Item
	feeds      []model.Feed
	folders    []model.Folder
	updated    map[int64]model.ItemStatus
	markedRead *model.MarkFilter
	lastList   model.ItemFilter
}

func (s *grTestStorage) UpdateItem(id int64, p model.UpdateItemParams) bool {
	s.updated[id] = *p.Status
	return true
}
func (s *grTestStorage) MarkItemsRead(f model.MarkFilter) bool { s.markedRead = &f; return true }
func (s *grTestStorage) ListFeeds() []model.Feed               { return s.feeds }
func (s *grTestStorage) ListFolders() []model.Folder           { return s.folders }
func (s *grTestStorage) GetFeed(id int64) *model.Feed {
	for _, f := range s.feeds {
		if f.Id == id {
			return &f
		}
	}
	return nil
}
func (s *grTestStorage) FeedStats() []model.FeedStat {
	return []model.FeedStat{{FeedId: 1, UnreadCount: 3}}
}
func (s *grTestStorage) ListItems(f model.ItemFilter, limit int, newestFirst bool, withContent bool) []model.Item {
	s.lastList = f
	out := []model.Item{}
	for _, it := range s.items {
		if f.IDs != nil && !slices.Contains(*f.IDs, it.Id) {
			continue
		}
		out = append(out, *it)
	}
	return out
}

type grTest struct {
	db      *grTestStorage
	handler http.Handler
	auth    string
}

func newGRTest(t *testing.T) *grTest {
	t.Helper()
	folder := int64(10)
	db := &grTestStorage{
		updated: map[int64]model.ItemStatus{},
		items: map[int64]*model.Item{
			1: {Id: 1, FeedId: 1, Title: "unread", Status: model.UNREAD, Date: time.Unix(1700000000, 0), DateArrived: time.Unix(1800000000, 0)},
			2: {Id: 2, FeedId: 1, Title: "starred", Status: model.STARRED, Date: time.Unix(1700000000, 0)},
		},
		feeds:   []model.Feed{{Id: 1, FolderId: &folder, Title: "Feed", FeedLink: "http://x/feed", Link: "http://x", Icon: &testIcon}},
		folders: []model.Folder{{Id: 10, Title: "News"}},
	}
	server := NewServer("127.0.0.1:8000")
	server.Storage = NewLocalStorage(db)
	server.Auth = NewLocalAuthProvider("u", "p", "")
	g := &grTest{db: db, handler: server.Handler()}

	rec := g.do("POST", "/greader/accounts/ClientLogin", url.Values{"Email": {"u"}, "Passwd": {"p"}}, false)
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if v, ok := strings.CutPrefix(line, "Auth="); ok {
			g.auth = v
		}
	}
	if g.auth == "" {
		t.Fatalf("login failed: %d %q", rec.Code, rec.Body.String())
	}
	return g
}

func (g *grTest) do(method, path string, form url.Values, authed bool) *httptest.ResponseRecorder {
	var req *http.Request
	if method == "GET" {
		req = httptest.NewRequest(method, path+"?"+form.Encode(), nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if authed {
		req.Header.Set("Authorization", "GoogleLogin auth="+g.auth)
	}
	rec := httptest.NewRecorder()
	g.handler.ServeHTTP(rec, req)
	return rec
}

func (g *grTest) post(path string, form url.Values) *httptest.ResponseRecorder {
	tok := g.do("GET", "/greader/reader/api/0/token", nil, true).Body.String()
	form.Set("T", tok)
	return g.do("POST", "/greader/reader/api/0/"+path, form, true)
}

func TestGReaderBadLogin(t *testing.T) {
	g := newGRTest(t)
	rec := g.do("POST", "/greader/accounts/ClientLogin", url.Values{"Email": {"u"}, "Passwd": {"bad"}}, false)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
}

func TestGReaderRequiresAuth(t *testing.T) {
	g := newGRTest(t)
	rec := g.do("GET", "/greader/reader/api/0/subscription/list", nil, false)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}
}

func TestGReaderWriteRequiresPostToken(t *testing.T) {
	g := newGRTest(t)
	rec := g.do("POST", "/greader/reader/api/0/edit-tag", url.Values{"i": {"1"}, "a": {grStateRead}}, true)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
	if len(g.db.updated) != 0 {
		t.Fatal("request without token had side effects")
	}
}

func TestGReaderSubscriptionList(t *testing.T) {
	g := newGRTest(t)
	rec := g.do("GET", "/greader/reader/api/0/subscription/list", url.Values{"output": {"json"}}, true)
	var resp struct {
		Subscriptions []grSubscription `json:"subscriptions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Subscriptions) != 1 || resp.Subscriptions[0].ID != "feed/1" ||
		resp.Subscriptions[0].Categories[0].ID != "user/-/label/News" {
		t.Fatalf("unexpected: %s", rec.Body.String())
	}
}

func TestGReaderEditTag(t *testing.T) {
	g := newGRTest(t)
	// long-hex and decimal ids both work
	rec := g.post("edit-tag", url.Values{"i": {grItemID(1)}, "a": {grStateStarred}})
	if rec.Body.String() != "OK" || g.db.updated[1] != model.STARRED {
		t.Fatalf("star failed: %q %v", rec.Body.String(), g.db.updated)
	}
	g.db.updated = map[int64]model.ItemStatus{}
	g.post("edit-tag", url.Values{"i": {"1"}, "a": {grStateRead}})
	if g.db.updated[1] != model.READ {
		t.Fatalf("read failed: %v", g.db.updated)
	}
}

func TestGReaderEditTagKeepsStarred(t *testing.T) {
	g := newGRTest(t)
	g.post("edit-tag", url.Values{"i": {"2"}, "a": {grStateRead}})
	g.post("edit-tag", url.Values{"i": {"2"}, "r": {grStateRead}})
	if len(g.db.updated) != 0 {
		t.Fatalf("starred item was downgraded: %v", g.db.updated)
	}
	g.post("edit-tag", url.Values{"i": {"2"}, "r": {grStateStarred}})
	if g.db.updated[2] != model.READ {
		t.Fatalf("unstar should yield read: %v", g.db.updated)
	}
}

func TestGReaderMarkAllAsReadFeed(t *testing.T) {
	g := newGRTest(t)
	g.post("mark-all-as-read", url.Values{"s": {"feed/1"}, "ts": {"1700000000000000"}})
	f := g.db.markedRead
	if f == nil || f.FeedID == nil || *f.FeedID != 1 || f.Before == nil || f.Before.Unix() != 1700000000 {
		t.Fatalf("unexpected filter: %#v", f)
	}
}

func TestGReaderItemIDsUnreadFilter(t *testing.T) {
	g := newGRTest(t)
	rec := g.do("GET", "/greader/reader/api/0/stream/items/ids", url.Values{
		"s": {grStateReadingList}, "xt": {grStateRead}, "n": {"10"},
	}, true)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "itemRefs") {
		t.Fatalf("unexpected: %d %s", rec.Code, rec.Body.String())
	}
	if s := g.db.lastList.Status; s == nil || *s != model.UNREAD {
		t.Fatalf("expected unread filter, got %#v", s)
	}
}

func TestGReaderStreamContentsCategories(t *testing.T) {
	g := newGRTest(t)
	rec := g.do("GET", "/greader/reader/api/0/stream/contents/"+grStateReadingList, nil, true)
	var resp struct {
		Items []grItem `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	for _, it := range resp.Items {
		has := func(tag string) bool {
			for _, c := range it.Categories {
				if c == tag {
					return true
				}
			}
			return false
		}
		if len(it.Canonical) != 1 || len(it.Alternate) != 1 {
			t.Fatalf("expected canonical and alternate links: %+v", it)
		}
		if it.Title == "starred" && !(has(grStateRead) && has(grStateStarred)) {
			t.Fatalf("starred item categories: %v", it.Categories)
		}
		if it.Title == "unread" && has(grStateRead) {
			t.Fatalf("unread item marked read: %v", it.Categories)
		}
	}
}

func TestGReaderTimestamp(t *testing.T) {
	for _, raw := range []string{"1700000000", "1700000000000", "1700000000000000", "1700000000000000000"} {
		got := grTimestamp(raw)
		if got == nil || got.Unix() != 1700000000 {
			t.Fatalf("%s -> %v", raw, got)
		}
	}
}

func TestGReaderFreshRSSPath(t *testing.T) {
	g := newGRTest(t)
	// ReadKit-style: FreshRSS "api/greader.php" path prefix
	tok := g.do("GET", "/greader/api/greader.php/reader/api/0/token", nil, true).Body.String()
	rec := g.do("POST", "/greader/api/greader.php/reader/api/0/edit-tag",
		url.Values{"T": {tok}, "i": {"1"}, "a": {grStateRead}}, true)
	if rec.Code != http.StatusOK || g.db.updated[1] != model.READ {
		t.Fatalf("unexpected: %d %q %v", rec.Code, rec.Body.String(), g.db.updated)
	}
}

func TestGReaderItemContentsNeedsNoToken(t *testing.T) {
	g := newGRTest(t)
	rec := g.do("POST", "/greader/reader/api/0/stream/items/contents", url.Values{"i": {"1"}}, true)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "unread") {
		t.Fatalf("unexpected: %d %s", rec.Code, rec.Body.String())
	}
}

func TestGReaderUnknownEndpoint(t *testing.T) {
	g := newGRTest(t)
	if rec := g.do("GET", "/greader/reader/api/0/nope", nil, true); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
}

func TestGReaderCrawlTimeIsArrivalTime(t *testing.T) {
	g := newGRTest(t)
	rec := g.do("GET", "/greader/reader/api/0/stream/contents/"+grStateReadingList, nil, true)
	var resp struct {
		Items []grItem `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	for _, it := range resp.Items {
		if it.Title != "unread" {
			continue
		}
		if it.CrawlTimeMsec != "1800000000000" || it.TimestampUsec != "1800000000000000" || it.Published != 1700000000 {
			t.Fatalf("crawl=%s usec=%s published=%d", it.CrawlTimeMsec, it.TimestampUsec, it.Published)
		}
	}
}

func TestGReaderOldestTimeFiltersByArrival(t *testing.T) {
	g := newGRTest(t)
	g.do("GET", "/greader/reader/api/0/stream/items/ids", url.Values{"ot": {"1800000000"}, "nt": {"1900000000"}}, true)
	f := g.db.lastList
	if f.ArrivedSince == nil || f.ArrivedSince.Unix() != 1800000000 ||
		f.ArrivedUntil == nil || f.ArrivedUntil.Unix() != 1900000000 {
		t.Fatalf("unexpected filter: %+v", f)
	}
}

func (g *grTest) subscriptionIconURL(t *testing.T) string {
	t.Helper()
	rec := g.do("GET", "/greader/reader/api/0/subscription/list", nil, true)
	var resp struct {
		Subscriptions []grSubscription `json:"subscriptions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp.Subscriptions[0].IconURL
}

func TestGReaderIconServedViaSignedURL(t *testing.T) {
	g := newGRTest(t)
	iconURL := g.subscriptionIconURL(t)
	if !strings.HasPrefix(iconURL, "http://example.com/greader/icon/1?sig=") {
		t.Fatalf("unexpected icon url %q", iconURL)
	}

	// clients fetch icons without the Authorization header
	u, _ := url.Parse(iconURL)
	rec := g.do("GET", u.Path, u.Query(), false)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" ||
		rec.Body.String() != string(testIcon) {
		t.Fatalf("unexpected: %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
}

func TestGReaderIconRejectsBadSignature(t *testing.T) {
	g := newGRTest(t)
	for _, sig := range []string{"", "deadbeef"} {
		rec := g.do("GET", "/greader/icon/1", url.Values{"sig": {sig}}, false)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("sig %q: expected 404, got %d", sig, rec.Code)
		}
	}
	// a signature for one feed must not unlock another
	u, _ := url.Parse(g.subscriptionIconURL(t))
	if rec := g.do("GET", "/greader/icon/2", u.Query(), false); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
}
