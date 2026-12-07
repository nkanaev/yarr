package server

import (
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/nkanaev/yarr/src/storage"
)

const outpostThemeLink = `<link rel="stylesheet" href="/.outpost/theme.css">`

func indexBody(t *testing.T, s *Server) string {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handler().ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	return rec.Body.String()
}

// Behind the gateway the page links Outpost's theme ahead of yarr's own
// stylesheets, so app.css's var(--op-*) can read it. Without the gateway
// nothing serves it, so the link would only be a 404 on every load.
func TestOutpostThemeLink(t *testing.T) {
	db, _ := storage.New(":memory:")
	s := NewServer(db, "127.0.0.1:8000")

	if body := indexBody(t, s); strings.Contains(body, "/.outpost/theme.css") {
		t.Error("index links the Outpost theme without the gateway")
	}

	s.OutpostGateway = true
	body := indexBody(t, s)
	at, own := strings.Index(body, outpostThemeLink), strings.Index(body, "/static/stylesheets/base.css")
	if at < 0 || own < 0 || at > own {
		t.Errorf("theme link at %d, base.css at %d; want the theme first", at, own)
	}
}

// A reader who never saved a theme gets the Outpost one behind the gateway;
// a saved choice, even "auto", stands, and nothing changes without it.
func TestOutpostThemeDefault(t *testing.T) {
	db, _ := storage.New(":memory:")
	s := NewServer(db, "127.0.0.1:8000")

	if got := s.publicSettings()["theme_name"]; got != "auto" {
		t.Errorf("no gateway: theme_name = %v, want auto", got)
	}
	s.OutpostGateway = true
	if got := s.publicSettings()["theme_name"]; got != "outpost" {
		t.Errorf("gateway, nothing saved: theme_name = %v, want outpost", got)
	}
	if !strings.Contains(indexBody(t, s), `data-theme-pref="outpost"`) {
		t.Error("index does not carry the outpost default to the page")
	}
	db.UpdateSettings(map[string]interface{}{"theme_name": "auto"})
	if got := s.publicSettings()["theme_name"]; got != "auto" {
		t.Errorf("gateway, auto saved: theme_name = %v, want auto", got)
	}
}

// Every --op-* token app.css reads is one the Outpost service spec defines
// ("Using the Outpost theme"), and every read sits in a rule whose selector
// carries [data-outpost], which app.js sets only once the theme's tokens are
// there: that gate is what keeps yarr's own palette and sizes when the theme
// is absent.
func TestOutpostThemeTokens(t *testing.T) {
	raw, err := os.ReadFile("../assets/stylesheets/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	known := map[string]bool{}
	for _, k := range strings.Fields(`bg surface surface-raised rule text text-press text-dim field-edge layer-edge
		accent on-accent focus focus-core danger danger-plate on-danger danger-ink ok warn
		font-sans font-mono radius radius-pill
		text-base text-sm text-lg text-xl text-2xl text-ratio leading weight-strong
		space control-height density
		border-width shadow-1 shadow-2 overlay focus-width focus-offset duration-fast duration ease icon-size icon-stroke icon-join icon-cap`) {
		known[k] = true
	}
	start := strings.Index(css, "[data-outpost] {")
	if start < 0 {
		t.Fatal("app.css has no [data-outpost] block")
	}
	end := start + strings.Index(css[start:], "}")
	uses := regexp.MustCompile(`var\(--op-([a-z0-9-]+)`).FindAllStringSubmatchIndex(css, -1)
	if len(uses) == 0 {
		t.Fatal("app.css reads no --op-* token")
	}
	for _, m := range uses {
		name := css[m[2]:m[3]]
		if !known[name] {
			t.Errorf("app.css reads --op-%s, which the Outpost theme does not define", name)
		}
		open := strings.LastIndex(css[:m[0]], "{")
		sel := css[strings.LastIndex(css[:open], "}")+1 : open]
		if !strings.Contains(sel, "[data-outpost]") {
			t.Errorf("app.css reads --op-%s outside a [data-outpost] rule", name)
		}
	}
	// One lamp: the focus token is for focus, and red is for errors only.
	block := css[start:end]
	for _, want := range []string{"--focus-ring: var(--op-focus)", "--status-error: var(--op-danger-ink)"} {
		if !strings.Contains(block, want) {
			t.Errorf("[data-outpost] block lacks %q", want)
		}
	}
}
