package server

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// The feed_health tool reports what Settings → Feed health shows, with the
// same groups, thresholds and hold as feedHealthReport in app.js. Keep the
// two in step: the user should hear the same verdict from either.
const (
	healthQuietDays      = 90 // nothing new for this long is Quiet
	healthSkippedMinRead = 10 // read this many, none engaged, is Skipped
	healthSkippedHold    = 14 // days of recorded opens before Skipped is reported
)

type healthRow struct {
	id     int64
	title  string
	reason string
	sort   int64
}

func (s *Server) toolFeedHealth(args json.RawMessage) map[string]interface{} {
	var a struct {
		Days *int `json:"days"`
	}
	if len(args) > 0 && json.Unmarshal(args, &a) != nil {
		return textResult("days must be an integer", true)
	}
	days := 60
	if a.Days != nil {
		days = *a.Days
	}
	if days < 1 || days > 90 {
		return textResult("days must be between 1 and 90", true)
	}

	feeds := s.db.ListFeeds()
	if len(feeds) == 0 {
		return textResult("no feeds subscribed", false)
	}
	titles := make(map[int64]string, len(feeds))
	for _, f := range feeds {
		titles[f.Id] = f.Title
	}
	// a feed-wide rule (no keyword) is a decision already made
	ruled := make(map[int64]bool)
	for _, f := range s.db.ListFilters() {
		if f.Keyword == "" && f.FeedId != nil {
			ruled[*f.FeedId] = true
		}
	}

	now := time.Now()
	since := s.db.GetSettingsValueInt64("feed_health_since")
	readyOn := time.Unix(since, 0).Add(healthSkippedHold * 24 * time.Hour)
	skippedReady := since <= 0 || !now.Before(readyOn)
	window := s.db.FeedHealthWindow(days)
	health := s.db.FeedHealth(window)
	if health == nil {
		// a failed query: saying every feed is healthy would be wrong
		return textResult("couldn't read feed health; see the server log", true)
	}

	var broken, quiet, skipped []healthRow
	for _, h := range health {
		title, ok := titles[h.FeedId]
		if !ok {
			continue
		}
		row := healthRow{id: h.FeedId, title: title}
		switch {
		case h.Error != "":
			row.reason = "fetch error: " + h.Error
			broken = append(broken, row)
		case h.LastArrived == nil:
			row.reason = "never had an article"
			quiet = append(quiet, row)
		case now.Sub(*h.LastArrived) >= healthQuietDays*24*time.Hour:
			row.reason = "last new article " + daysAgo(now, *h.LastArrived)
			row.sort = h.LastArrived.Unix()
			quiet = append(quiet, row)
		default:
			read := h.Arrived - h.Unread
			if skippedReady && !ruled[h.FeedId] && read >= healthSkippedMinRead && h.Engaged == 0 {
				row.reason = fmt.Sprintf("%d read, none opened, starred or saved", read)
				row.sort = -read
				skipped = append(skipped, row)
			}
		}
	}
	// by title, ignoring case, as the view's localeCompare does
	sort.SliceStable(broken, func(i, j int) bool {
		return strings.ToLower(broken[i].title) < strings.ToLower(broken[j].title)
	})
	sort.SliceStable(quiet, func(i, j int) bool { return quiet[i].sort < quiet[j].sort })
	sort.SliceStable(skipped, func(i, j int) bool { return skipped[i].sort < skipped[j].sort })

	var b strings.Builder
	if window == 1 {
		b.WriteString("Feed health over the last day")
	} else {
		fmt.Fprintf(&b, "Feed health over the last %d days", window)
	}
	if window < days {
		fmt.Fprintf(&b, " (opens are recorded from %s, so not the %d asked for)", time.Unix(since, 0).Format("2006-01-02"), days)
	}
	b.WriteString(".\n")
	group := func(name, about string, rows []healthRow) {
		if len(rows) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n%s (%d): %s\n", name, len(rows), about)
		for _, r := range rows {
			fmt.Fprintf(&b, "[%d] %s — %s\n", r.id, r.title, r.reason)
		}
	}
	group("Broken", "failing to fetch", broken)
	group("Quiet", fmt.Sprintf("nothing new in %d days", healthQuietDays), quiet)
	group("Skipped", "read but never opened", skipped)
	if len(broken)+len(quiet)+len(skipped) == 0 {
		if skippedReady {
			b.WriteString("\nEvery feed is earning its place.\n")
		} else {
			b.WriteString("\nNo broken or quiet feeds.\n")
		}
	}
	if !skippedReady {
		fmt.Fprintf(&b, "\nSkipped feeds aren't reported until %s, after two weeks of recorded opens.\n", readyOn.Format("2006-01-02"))
	}
	b.WriteString("\nOpens are recorded by the web UI only. To drop a feed, use unsubscribe. Each feed is listed once, in the first group it fits; healthy feeds aren't listed.")
	return textResult(b.String(), false)
}

func daysAgo(now, t time.Time) string {
	days := int(now.Sub(t).Hours() / 24)
	switch {
	case days < 60:
		return fmt.Sprintf("%d days ago", days)
	case days < 365:
		return fmt.Sprintf("%d months ago", days/30)
	}
	return "over a year ago"
}
