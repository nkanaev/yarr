package storage

import (
	"testing"
	"time"
)

// A keyword is a literal substring, at ingest and in "apply to existing"
// alike: "%" or "_" must not turn one rule into a match for every article
// (a mute rule would delete the whole unread backlog).
func TestApplyFiltersWildcardKeyword(t *testing.T) {
	db := testDB()
	feed := db.CreateFeed("feed", "", "", "http://test/feed", nil)
	db.CreateItems([]Item{
		{GUID: "a", FeedId: feed.Id, Title: "plain title", Date: time.Now()},
		{GUID: "b", FeedId: feed.Id, Title: "another one", Date: time.Now()},
		{GUID: "c", FeedId: feed.Id, Title: "100% sure", Date: time.Now()},
		{GUID: "d", FeedId: feed.Id, Title: "snake_case", Date: time.Now()},
	})
	db.CreateFilter("mute", "%", nil)
	db.CreateFilter("read", "_", &feed.Id)

	if n := db.ApplyFiltersToUnread(); n != 2 {
		t.Errorf("affected %d, want 2 (only the titles containing %% or _)", n)
	}
	unread := UNREAD
	if got := db.CountItems(ItemFilter{FeedID: &feed.Id, Status: &unread}); got != 2 {
		t.Errorf("%d unread left, want 2 untouched", got)
	}
	if filterMatch(Filter{Keyword: "%"}, feed.Id, "plain title") {
		t.Error("ingest matched % as a wildcard")
	}
}
