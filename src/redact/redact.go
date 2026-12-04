// Package redact keeps credentials that ride in URLs out of the log. A feed
// URL may carry them (http://user:pass@host/feed?token=…), and so may the
// legacy Instapaper request, and logs are readable by every Outpost admin.
package redact

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var userinfo = regexp.MustCompile(`//[^/?#]*@`)

// URL drops the userinfo and replaces a non-empty query with "?…", leaving
// enough of the address to tell which feed or page it was.
func URL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		// Unparseable: cut by hand rather than log it whole.
		s := userinfo.ReplaceAllString(raw, "//")
		if i := strings.IndexByte(s, '?'); i >= 0 && i < len(s)-1 {
			s = s[:i] + "?…"
		}
		return s
	}
	u.User = nil
	q := u.RawQuery != ""
	u.RawQuery, u.ForceQuery = "", false
	s := u.String()
	if q {
		s += "?…"
	}
	return s
}

// Err returns err's message with the URL of any *url.Error in its chain
// redacted. It edits the message, not the error, because a wrapping
// fmt.Errorf has already copied the URL into its own text.
func Err(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	var ue *url.Error
	if errors.As(err, &ue) && ue.URL != "" {
		msg = strings.ReplaceAll(msg, ue.URL, URL(ue.URL))
		// url.Error quotes the URL (%q), so its escaped form may appear instead
		if q := strings.Trim(strconv.Quote(ue.URL), `"`); q != ue.URL {
			msg = strings.ReplaceAll(msg, q, URL(ue.URL))
		}
	}
	return msg
}
