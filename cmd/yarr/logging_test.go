package main

import (
	"bytes"
	"encoding/json"
	"log"
	"log/slog"
	"os"
	"strings"
	"testing"
)

// Every line carries a level Outpost can read, and trouble goes to stderr,
// including lines the log package writes.
func TestSplitHandler(t *testing.T) {
	var out, errw bytes.Buffer
	prev := slog.Default()
	setupLogging(&out, &errw)
	defer func() {
		slog.SetDefault(prev)
		log.SetOutput(os.Stderr)
		log.SetFlags(log.LstdFlags)
	}()

	log.Print("from log")
	slog.Info("plain")
	slog.Warn("careful")
	slog.Error("broken")

	lines := func(b *bytes.Buffer) []map[string]any {
		var got []map[string]any
		for _, l := range strings.Split(strings.TrimSpace(b.String()), "\n") {
			var m map[string]any
			if err := json.Unmarshal([]byte(l), &m); err != nil {
				t.Fatalf("not JSON: %q", l)
			}
			got = append(got, m)
		}
		return got
	}
	o, e := lines(&out), lines(&errw)
	if len(o) != 2 || o[0]["msg"] != "from log" || o[0]["level"] != "INFO" || o[1]["msg"] != "plain" {
		t.Errorf("stdout: %v", o)
	}
	if len(e) != 2 || e[0]["level"] != "WARN" || e[1]["level"] != "ERROR" {
		t.Errorf("stderr: %v", e)
	}
	if src, _ := o[0]["source"].(string); !strings.HasPrefix(src, "logging_test.go:") {
		t.Errorf("log package line source: %q", src)
	}
}
