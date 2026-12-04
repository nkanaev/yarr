package server

import (
	"testing"

	"github.com/nkanaev/yarr/src/storage"
)

// Under the Outpost theme the reading font is a setting of its own, empty
// (the theme's face) until the reader picks one, and saving it leaves
// yarr's own theme_font alone.
func TestOutpostReadingFont(t *testing.T) {
	db, _ := storage.New(":memory:")
	s := NewServer(db, "127.0.0.1:8000")
	s.OutpostGateway = true

	settings := s.publicSettings()
	if got, ok := settings["theme_font_outpost"]; !ok || got != "" {
		t.Errorf("theme_font_outpost = %v (present %v), want empty", got, ok)
	}
	if got := settings["theme_font"]; got != "serif" {
		t.Errorf("theme_font = %v, want serif", got)
	}

	db.UpdateSettings(map[string]interface{}{"theme_font_outpost": "monospace"})
	settings = s.publicSettings()
	if got := settings["theme_font_outpost"]; got != "monospace" {
		t.Errorf("saved theme_font_outpost = %v, want monospace", got)
	}
	if got := settings["theme_font"]; got != "serif" {
		t.Errorf("theme_font = %v after saving the Outpost font, want serif", got)
	}
}
