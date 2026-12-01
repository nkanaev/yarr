package storage

import (
	"net/url"
	"strings"
)

// safeLink returns link if it is safe to put in an href or window.open:
// http, https or mailto, or a scheme-less relative link. Anything else
// (javascript:, data:, vbscript:, a malformed URL) comes back empty. Item
// and site links come from untrusted feeds, and the UI binds them as-is.
func safeLink(link string) string {
	link = strings.TrimSpace(link)
	if link == "" {
		return ""
	}
	// url.Parse rejects control characters, which browsers would strip
	// ("java\tscript:"), so a link that parses has the scheme a browser sees.
	u, err := url.Parse(link)
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "", "http", "https", "mailto":
		return link
	}
	return ""
}

// safeFeedLink reports whether a feed link may be stored: http, https, or no
// scheme at all. It's the address yarr fetches and the row menu's Feed link,
// so it gets safeLink's check without mailto. It can't simply be blanked like
// a site link: feed_link is unique and required, so an unsafe one is refused.
func safeFeedLink(link string) bool {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "", "http", "https":
		return true
	}
	return false
}
