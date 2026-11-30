package redact

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestURL(t *testing.T) {
	for in, want := range map[string]string{
		"http://alice:hunter2@example.com/feed.xml?token=QUERYSECRET": "http://example.com/feed.xml?…",
		"https://example.com/feed.xml":                                "https://example.com/feed.xml",
		"https://bob@example.com/a?":                                  "https://example.com/a",
		"https://example.com/a#frag":                                  "https://example.com/a#frag",
		"http://alice:hunter2@exa mple.com:x/?token=QUERYSECRET":      "http://exa mple.com:x/?…",
		"example.com/rss?key=QUERYSECRET":                             "example.com/rss?…",
	} {
		if got := URL(in); got != want {
			t.Errorf("URL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestErr(t *testing.T) {
	_, err := http.Get("http://alice:hunter2@127.0.0.1:1/feed.xml?token=QUERYSECRET")
	if err == nil {
		t.Skip("something answered on port 1")
	}
	for _, e := range []error{err, fmt.Errorf("instapaper: %w", err)} {
		msg := Err(e)
		if strings.Contains(msg, "hunter2") || strings.Contains(msg, "QUERYSECRET") || strings.Contains(msg, "alice") {
			t.Errorf("Err leaked a credential: %s", msg)
		}
		if !strings.Contains(msg, "127.0.0.1:1/feed.xml?…") {
			t.Errorf("Err dropped the address: %s", msg)
		}
	}
	if got := Err(errors.New("plain")); got != "plain" {
		t.Errorf("Err(plain) = %q", got)
	}
	if Err(nil) != "" {
		t.Error("Err(nil) not empty")
	}
}
