package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// splitHandler writes one JSON object per line, sending WARN and above to
// one writer and the rest to another. A supervisor reads a level from the
// JSON, and stderr is what still marks trouble for anything that reads only
// the stream (Outpost service spec, section 7).
type splitHandler struct {
	out, err slog.Handler
}

func newSplitHandler(out, errw io.Writer) *splitHandler {
	opts := &slog.HandlerOptions{AddSource: true, ReplaceAttr: shortSource}
	return &splitHandler{out: slog.NewJSONHandler(out, opts), err: slog.NewJSONHandler(errw, opts)}
}

func (h *splitHandler) pick(l slog.Level) slog.Handler {
	if l >= slog.LevelWarn {
		return h.err
	}
	return h.out
}

func (h *splitHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.pick(l).Enabled(ctx, l)
}

func (h *splitHandler) Handle(ctx context.Context, r slog.Record) error {
	return h.pick(r.Level).Handle(ctx, r)
}

func (h *splitHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return &splitHandler{out: h.out.WithAttrs(as), err: h.err.WithAttrs(as)}
}

func (h *splitHandler) WithGroup(name string) slog.Handler {
	return &splitHandler{out: h.out.WithGroup(name), err: h.err.WithGroup(name)}
}

// shortSource keeps the source location as "file.go:123", what
// log.Lshortfile used to print, rather than slog's nested object.
func shortSource(_ []string, a slog.Attr) slog.Attr {
	if a.Key != slog.SourceKey {
		return a
	}
	if src, ok := a.Value.Any().(*slog.Source); ok && src != nil {
		return slog.String(slog.SourceKey, fmt.Sprintf("%s:%d", filepath.Base(src.File), src.Line))
	}
	return a
}

// setupLogging makes slog the default, writing to out and errw. Lines from
// the log package come through it at INFO, still with their source: slog
// captures the caller only if log's flags ask for a file when it takes over.
func setupLogging(out, errw io.Writer) {
	log.SetFlags(log.Lshortfile)
	slog.SetDefault(slog.New(newSplitHandler(out, errw)))
}

// fatal logs at ERROR, so it reaches stderr, and exits non-zero, which
// log.Fatal would do from stdout at no level at all.
func fatal(msg string, args ...any) {
	// The caller's location, not this function's.
	var pcs [1]uintptr
	runtime.Callers(2, pcs[:])
	r := slog.NewRecord(time.Now(), slog.LevelError, msg, pcs[0])
	r.Add(args...)
	_ = slog.Default().Handler().Handle(context.Background(), r) // exiting either way
	os.Exit(1)
}
