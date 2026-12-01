package storage

import "testing"

func TestSafeLink(t *testing.T) {
	keep := []string{
		"https://example.com/post",
		"http://example.com/post?a=1#b",
		"HTTPS://EXAMPLE.COM/",
		"mailto:editor@example.com",
		"/relative/post",
		"",
	}
	for _, link := range keep {
		if got := safeLink(link); got != link {
			t.Errorf("safeLink(%q) = %q, want it kept", link, got)
		}
	}
	drop := []string{
		"javascript:alert(1)",
		"JavaScript:alert(1)",
		"  javascript:alert(1)",
		"java\tscript:alert(1)",
		"\x01javascript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"vbscript:msgbox(1)",
		"file:///etc/passwd",
	}
	for _, link := range drop {
		if got := safeLink(link); got != "" {
			t.Errorf("safeLink(%q) = %q, want empty", link, got)
		}
	}
}

func TestCreateItemsClearsUnsafeLink(t *testing.T) {
	db := testDB()
	feed := db.CreateFeed("f", "", "", "https://f.example/rss", nil)
	db.CreateItems([]Item{
		{GUID: "bad", FeedId: feed.Id, Title: "bad", Link: "javascript:alert(document.cookie)"},
		{GUID: "good", FeedId: feed.Id, Title: "good", Link: "https://f.example/good"},
	})
	if got := getItem(db, "bad").Link; got != "" {
		t.Errorf("unsafe item link stored as %q", got)
	}
	if got := getItem(db, "good").Link; got != "https://f.example/good" {
		t.Errorf("safe item link stored as %q", got)
	}
}

func TestCreateFeedChecksLinks(t *testing.T) {
	db := testDB()
	feed := db.CreateFeed("f", "", "javascript:alert(1)", "https://f.example/rss", nil)
	if feed == nil {
		t.Fatal("feed with a safe feed link was refused")
	}
	if got := db.GetFeed(feed.Id).Link; got != "" {
		t.Errorf("unsafe site link stored as %q", got)
	}
	for _, feedLink := range []string{"javascript:alert(1)", "data:text/xml,<rss/>", "mailto:x@f.example"} {
		if db.CreateFeed("x", "", "", feedLink, nil) != nil {
			t.Errorf("CreateFeed accepted feed link %q", feedLink)
		}
	}
}

func TestUpdateFeedLinkRefusesUnsafe(t *testing.T) {
	db := testDB()
	feed := db.CreateFeed("f", "", "", "https://f.example/rss", nil)
	if db.UpdateFeedLink(feed.Id, "javascript:alert(1)") {
		t.Error("UpdateFeedLink accepted a javascript: link")
	}
	if got := db.GetFeed(feed.Id).FeedLink; got != "https://f.example/rss" {
		t.Errorf("feed link changed to %q", got)
	}
	if !db.UpdateFeedLink(feed.Id, "https://f.example/atom") {
		t.Error("UpdateFeedLink refused an https link")
	}
}

func TestMigrationClearsStoredUnsafeLinks(t *testing.T) {
	db := testDB()
	// rows stored before the check, written straight to the table
	if _, err := db.db.Exec(`insert into feeds (id, title, link, feed_link) values
		(1, 'bad', 'javascript:alert(1)', 'https://bad.example/rss'),
		(2, 'good', 'https://good.example/', 'https://good.example/rss')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`insert into items (guid, feed_id, title, link, content, date, date_arrived, status) values
		('a', 1, 'a', ' JavaScript:alert(1)', '', '2026-01-01', '2026-01-01', 0),
		('b', 1, 'b', 'https://bad.example/b', '', '2026-01-01', '2026-01-01', 0),
		('c', 1, 'c', 'mailto:x@example.com', '', '2026-01-01', '2026-01-01', 0)`); err != nil {
		t.Fatal(err)
	}
	tx, err := db.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := m15_clear_unsafe_links(tx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"a": "", "b": "https://bad.example/b", "c": "mailto:x@example.com"}
	for guid, link := range want {
		if got := getItem(db, guid).Link; got != link {
			t.Errorf("item %s link = %q, want %q", guid, got, link)
		}
	}
	if got := db.GetFeed(1).Link; got != "" {
		t.Errorf("feed 1 link = %q, want empty", got)
	}
	if got := db.GetFeed(2).Link; got != "https://good.example/" {
		t.Errorf("feed 2 link = %q", got)
	}
}
