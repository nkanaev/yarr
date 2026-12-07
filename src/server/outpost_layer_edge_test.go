package server

import (
	"os"
	"strings"
	"testing"
)

// Under the theme a floating layer's rim is the theme's layer edge. The rule
// it took before is 1.07:1 on the raised surface in night's dark, so in a
// flat theme the menus, dialogs and palette had no edge.
func TestOutpostFloatingRimIsTheLayerEdge(t *testing.T) {
	raw, err := os.ReadFile("../assets/stylesheets/app.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "body[data-outpost] { --overlay-edge: var(--op-layer-edge, var(--border-subtle)); }") {
		t.Error("the floating rim under the theme isn't the theme's layer edge")
	}
}
