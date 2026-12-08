package model

import "testing"

func TestSettingsSet(t *testing.T) {
	s := SettingsDefault()

	if err := s.Set("theme_name", []byte(`"night"`)); err != nil {
		t.Fatal(err)
	}
	if err := s.Set("refresh_rate", []byte(`30`)); err != nil {
		t.Fatal(err)
	}
	if s.ThemeName != "night" || s.RefreshRate != 30 {
		t.Fatalf("got theme %q, refresh %d", s.ThemeName, s.RefreshRate)
	}

	if err := s.Set("unknown", []byte(`1`)); err != nil {
		t.Fatalf("unknown key: unexpected error %v", err)
	}
	if err := s.Set("refresh_rate", []byte(`"nope"`)); err == nil {
		t.Fatal("invalid value: expected error")
	}
	if s.RefreshRate != 30 {
		t.Fatalf("invalid value changed refresh rate to %d", s.RefreshRate)
	}
}
