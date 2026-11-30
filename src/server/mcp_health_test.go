package server

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nkanaev/yarr/src/storage"
)

// healthMCPServer builds a server on a file database, so the test can reach
// the rows that no API moves: when recording began, and arrival times.
func healthMCPServer(t *testing.T) (*Server, *storage.Storage, *sql.DB) {
	t.Helper()
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	path := filepath.Join(t.TempDir(), "health.db")
	db, err := storage.New(path)
	if err != nil {
		t.Fatalf("storage.New: %v", err)
	}
	raw, err := sql.Open("sqlite3", path+"?_busy_timeout=5000")
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	t.Cleanup(func() { raw.Close(); db.Close() })
	return NewServer(db, "127.0.0.1:8000"), db, raw
}

func addItems(db *storage.Storage, feedId int64, prefix string, n int) {
	items := make([]storage.Item, n)
	for i := range items {
		guid := fmt.Sprintf("%s%d", prefix, i)
		items[i] = storage.Item{GUID: guid, FeedId: feedId, Title: guid, Date: time.Now()}
	}
	db.CreateItems(items)
}

func TestMCPFeedHealthGroups(t *testing.T) {
	srv, db, raw := healthMCPServer(t)
	// recording began a month ago, so Skipped is reported
	raw.Exec(`update settings set val = ? where key = 'feed_health_since'`, time.Now().Add(-30*24*time.Hour+time.Hour).Unix())

	broken := db.CreateFeed("Broken Feed", "", "", "http://test/broken", nil)
	db.SetFeedError(broken.Id, errors.New("404 Not Found"))
	db.CreateFeed("Empty Feed", "", "", "http://test/empty", nil)
	stale := db.CreateFeed("Stale Feed", "", "", "http://test/stale", nil)
	addItems(db, stale.Id, "st", 1)
	raw.Exec(`update items set date_arrived = ? where feed_id = ?`, time.Now().UTC().Add(-120*24*time.Hour), stale.Id)
	skipped := db.CreateFeed("Skipped Feed", "", "", "http://test/skipped", nil)
	addItems(db, skipped.Id, "sk", 12)
	db.MarkItemsRead(storage.MarkFilter{FeedID: &skipped.Id})
	ruled := db.CreateFeed("Ruled Feed", "", "", "http://test/ruled", nil)
	addItems(db, ruled.Id, "ru", 12)
	db.MarkItemsRead(storage.MarkFilter{FeedID: &ruled.Id})
	db.CreateFilter("read", "", &ruled.Id)
	healthy := db.CreateFeed("Healthy Feed", "", "", "http://test/healthy", nil)
	addItems(db, healthy.Id, "he", 12)
	db.MarkItemsRead(storage.MarkFilter{FeedID: &healthy.Id})
	raw.Exec(`update items set date_opened = ? where feed_id = ? and guid = 'he0'`, time.Now().UTC(), healthy.Id)

	text, isErr := callTextResult(t, srv, "feed_health", `{}`)
	if isErr {
		t.Fatalf("feed_health errored: %s", text)
	}
	for _, want := range []string{
		"over the last 30 days",
		"Broken (1)", fmt.Sprintf("[%d] Broken Feed — fetch error: 404 Not Found", broken.Id),
		"Quiet (2)", "Empty Feed — never had an article", "Stale Feed — last new article 4 months ago",
		"Skipped (1)", fmt.Sprintf("[%d] Skipped Feed — 12 read, none opened", skipped.Id),
	} {
		if !strings.Contains(text, want) {
			t.Errorf("report missing %q:\n%s", want, text)
		}
	}
	for _, not := range []string{"Healthy Feed", "Ruled Feed", "aren't reported until"} {
		if strings.Contains(text, not) {
			t.Errorf("report should not contain %q:\n%s", not, text)
		}
	}
	// the group order is fixed: Broken, then Quiet, then Skipped
	if b, q, s := strings.Index(text, "Broken ("), strings.Index(text, "Quiet ("), strings.Index(text, "Skipped ("); !(b < q && q < s) {
		t.Errorf("groups out of order:\n%s", text)
	}
}

// Until two weeks of opens are on file, every feed would look skipped, so
// the tool holds that group back and says when it will report it.
func TestMCPFeedHealthHoldsSkippedBack(t *testing.T) {
	srv, db, _ := healthMCPServer(t)
	feed := db.CreateFeed("Skipped Feed", "", "", "http://test/skipped", nil)
	addItems(db, feed.Id, "sk", 12)
	db.MarkItemsRead(storage.MarkFilter{FeedID: &feed.Id})

	text, isErr := callTextResult(t, srv, "feed_health", `{"days": 60}`)
	if isErr {
		t.Fatalf("feed_health errored: %s", text)
	}
	readyOn := time.Now().Add(14 * 24 * time.Hour).Format("2006-01-02")
	for _, want := range []string{"over the last day", "not the 60 asked for", "No broken or quiet feeds.", "aren't reported until " + readyOn} {
		if !strings.Contains(text, want) {
			t.Errorf("report missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Skipped Feed") {
		t.Errorf("Skipped listed before the hold ends:\n%s", text)
	}
}

func TestMCPFeedHealthValidation(t *testing.T) {
	srv, _, _ := healthMCPServer(t)
	if text, isErr := callTextResult(t, srv, "feed_health", `{}`); isErr || text != "no feeds subscribed" {
		t.Errorf("empty library: isErr=%v text=%q", isErr, text)
	}
	for _, args := range []string{`{"days": 0}`, `{"days": 91}`, `{"days": "soon"}`} {
		if _, isErr := callTextResult(t, srv, "feed_health", args); !isErr {
			t.Errorf("%s: want an error result", args)
		}
	}
}
