package main

import (
	"strings"
	"testing"
	"time"
)

func TestResolveDuratoin(t *testing.T) {
	for _, tc := range [...]struct {
		raw      string
		expected time.Duration
		error    bool
	}{
		{raw: "", expected: 30 * time.Second},
		{raw: "120s", expected: 120 * time.Second},
		{raw: "2m", expected: 2 * time.Minute},
		{raw: "abc", error: true},
		{raw: "0", error: true},
		{raw: "-5s", error: true},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			got, err := resolveDuration(tc.raw)
			if tc.error {
				if err == nil {
					t.Errorf("expected error for %q, got nil", tc.raw)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.expected {
				t.Errorf("got %v; want %v", got, tc.expected)
			}
		})
	}
}

func TestPasswordFromAuthfile(t *testing.T) {
	for _, tc := range [...]struct {
		authfile         string
		expectedUsername string
		expectedPassword string
		expectedError    bool
	}{
		{
			authfile:         "username:password",
			expectedUsername: "username",
			expectedPassword: "password",
			expectedError:    false,
		},
		{
			authfile:      "username-and-no-password",
			expectedError: true,
		},
		{
			authfile:         "username:password:with:columns",
			expectedUsername: "username",
			expectedPassword: "password:with:columns",
			expectedError:    false,
		},
		{
			authfile:      "",
			expectedError: true,
		},
		{
			authfile:      "   :   ",
			expectedError: true,
		},
	} {
		t.Run(tc.authfile, func(t *testing.T) {
			username, password, err := parseAuthfile(strings.NewReader(tc.authfile))
			if tc.expectedUsername != username {
				t.Errorf("expected username %q, got %q", tc.expectedUsername, username)
			}
			if tc.expectedPassword != password {
				t.Errorf("expected password %q, got %q", tc.expectedPassword, password)
			}
			if tc.expectedError && err == nil {
				t.Errorf("expected error, got nil")
			} else if !tc.expectedError && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

func TestRedactDB(t *testing.T) {
	for raw, want := range map[string]string{
		"/data/yarr.db": "/data/yarr.db",
		"postgres://user:secret@db:5432/yarr?sslmode=disable": "postgres://user:xxxxx@db:5432/yarr?sslmode=disable",
		"postgresql://user@db/yarr":                           "postgresql://user@db/yarr",
	} {
		if got := redactDB(raw); got != want {
			t.Errorf("redactDB(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestResolveRefreshRate(t *testing.T) {
	for _, tc := range [...]struct {
		raw     string
		minutes int64
		set     bool
		error   bool
	}{
		{raw: ""},
		{raw: "10m", minutes: 10, set: true},
		{raw: "1h", minutes: 60, set: true},
		{raw: "0", set: true},
		{raw: "0s", set: true},
		{raw: "90s", error: true},
		{raw: "-5m", error: true},
		{raw: "abc", error: true},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			minutes, set, err := resolveRefreshRate(tc.raw)
			if tc.error {
				if err == nil {
					t.Fatalf("expected error for %q", tc.raw)
				}
				return
			}
			if err != nil || minutes != tc.minutes || set != tc.set {
				t.Fatalf("got (%d, %v, %v), want (%d, %v)", minutes, set, err, tc.minutes, tc.set)
			}
		})
	}
}
