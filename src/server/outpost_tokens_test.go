package server

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/nkanaev/yarr/src/storage"
)

// cssRuleSelector is the selector of the rule whose body holds offset i.
func cssRuleSelector(css string, i int) string {
	open := strings.LastIndex(css[:i], "{")
	return css[strings.LastIndex(css[:open], "}")+1 : open]
}

// outpost.css maps the Outpost theme's border, shadow, scrim, focus, motion
// and icon tokens. Every token it reads is one the service spec defines
// ("The tokens"), and every read sits in a rule gated on [data-outpost], so
// yarr's own themes never see them.
func TestOutpostNewerTokens(t *testing.T) {
	raw, err := os.ReadFile("../assets/stylesheets/outpost.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	known := map[string]bool{}
	for _, k := range strings.Fields(`bg surface surface-raised rule text text-press text-dim field-edge
		accent on-accent focus focus-core danger danger-plate on-danger danger-ink ok warn
		font-sans font-mono radius radius-pill
		text-base text-sm text-lg text-xl text-2xl text-ratio leading weight-strong
		space control-height density
		border-width shadow-1 shadow-2 overlay focus-width focus-offset
		duration-fast duration ease icon-size icon-stroke icon-join icon-cap`) {
		known[k] = true
	}
	uses := regexp.MustCompile(`var\(--op-([a-z0-9-]+)`).FindAllStringSubmatchIndex(css, -1)
	if len(uses) == 0 {
		t.Fatal("outpost.css reads no --op-* token")
	}
	for _, m := range uses {
		name := css[m[2]:m[3]]
		if !known[name] {
			t.Errorf("outpost.css reads --op-%s, which the Outpost theme does not define", name)
		}
		if !strings.Contains(cssRuleSelector(css, m[0]), "[data-outpost]") {
			t.Errorf("outpost.css reads --op-%s outside a [data-outpost] rule", name)
		}
	}
}

// The roles outpost.css sets are unset outside the theme, so every rule
// that reads one names yarr's own value as its fallback; a bare read would
// drop the property whenever the theme, or the token, is absent.
func TestOutpostNewerRolesFallBack(t *testing.T) {
	roles := `border-width|edge-width|shadow-1|shadow-2|overlay|focus-width|focus-offset|duration-fast|duration|ease|icon-size|icon-stroke|icon-join|icon-cap`
	read := regexp.MustCompile(`var\(--(` + roles + `)\s*([,)])`)
	set := regexp.MustCompile(`(?m)^\s*--(` + roles + `):`)
	reads := 0
	for _, file := range []string{"../assets/stylesheets/base.css", "../assets/stylesheets/app.css", "../assets/stylesheets/outpost.css"} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		css := string(raw)
		for _, m := range read.FindAllStringSubmatch(css, -1) {
			reads++
			if m[2] != "," {
				t.Errorf("%s reads --%s with no fallback", file, m[1])
			}
		}
		for _, loc := range set.FindAllStringIndex(css, -1) {
			if !strings.Contains(cssRuleSelector(css, loc[0]), "[data-outpost]") {
				t.Errorf("%s sets a role outside a [data-outpost] rule: %q", file, strings.TrimSpace(css[loc[0]:loc[1]]))
			}
		}
	}
	if reads == 0 {
		t.Error("no stylesheet reads the newer roles")
	}
}

// The page links outpost.css after app.css, with or without the gateway (it
// is inert without the theme), and it is cached for the offline shell.
func TestOutpostStylesheetLinked(t *testing.T) {
	db, _ := storage.New(":memory:")
	s := NewServer(db, "127.0.0.1:8000")
	for _, gateway := range []bool{false, true} {
		s.OutpostGateway = gateway
		body := indexBody(t, s)
		app, op := strings.Index(body, "/static/stylesheets/app.css"), strings.Index(body, "/static/stylesheets/outpost.css")
		if op < 0 || app < 0 || op < app {
			t.Errorf("gateway %v: app.css at %d, outpost.css at %d; want outpost.css after app.css", gateway, app, op)
		}
	}
	sw, err := os.ReadFile("../assets/sw.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sw), "'./static/stylesheets/outpost.css'") {
		t.Error("sw.js does not cache outpost.css")
	}
}
