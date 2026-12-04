package server

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The border, shadow, scrim, focus, motion and icon roles the Outpost theme
// maps (app.css's [data-outpost] block) are unset outside it, so every rule
// that reads one names yarr's own value as its fallback; a bare read would
// drop the property whenever the theme, or the token, is absent.
// TestOutpostThemeTokens checks the tokens themselves.
func TestOutpostNewerRolesFallBack(t *testing.T) {
	roles := `border-width|edge-width|shadow-1|shadow-2|overlay|focus-width|focus-offset|duration-fast|duration|ease|icon-size|icon-stroke|icon-join|icon-cap`
	read := regexp.MustCompile(`var\(--(` + roles + `)\s*([,)])`)
	set := regexp.MustCompile(`(?m)^\s*--(` + roles + `):`)
	reads := 0
	for _, file := range []string{"../assets/stylesheets/base.css", "../assets/stylesheets/app.css"} {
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
		// the roles are set only where the theme is chosen
		for _, loc := range set.FindAllStringIndex(css, -1) {
			open := strings.LastIndex(css[:loc[0]], "{")
			sel := css[strings.LastIndex(css[:open], "}")+1 : open]
			if !strings.Contains(sel, "[data-outpost]") {
				t.Errorf("%s sets a role outside a [data-outpost] rule: %q", file, strings.TrimSpace(css[loc[0]:loc[1]]))
			}
		}
	}
	if reads == 0 {
		t.Error("no stylesheet reads the newer roles")
	}
}
