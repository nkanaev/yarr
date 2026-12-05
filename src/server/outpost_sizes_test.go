package server

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The size roles the Outpost theme maps (app.css, "The theme's sizes") are
// unset outside it, so every rule that reads one has to name yarr's own value
// as its fallback; a bare read would drop the property to its initial value
// whenever the theme, or its sizes, are absent.
func TestOutpostSizeRolesFallBack(t *testing.T) {
	roles := `text-base|text-xl|text-2xl|text-floor|leading|weight-strong|space|control-height|toolbar-height|view-item-pad`
	read := regexp.MustCompile(`var\(--(` + roles + `)\s*([,)])`)
	for _, file := range []string{"../assets/stylesheets/base.css", "../assets/stylesheets/app.css"} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		css := string(raw)
		if len(read.FindAllString(css, -1)) == 0 {
			t.Errorf("%s reads no size role", file)
		}
		for _, m := range read.FindAllStringSubmatch(css, -1) {
			if m[2] != "," {
				t.Errorf("%s reads --%s with no fallback", file, m[1])
			}
		}
		// the roles are set only where the theme is chosen
		set := regexp.MustCompile(`(?m)^\s*--(` + roles + `):`)
		for _, loc := range set.FindAllStringIndex(css, -1) {
			open := strings.LastIndex(css[:loc[0]], "{")
			sel := css[strings.LastIndex(css[:open], "}")+1 : open]
			if !strings.Contains(sel, "[data-outpost]") {
				t.Errorf("%s sets a size role outside a [data-outpost] rule: %q", file, strings.TrimSpace(css[loc[0]:loc[1]]))
			}
		}
	}
}
