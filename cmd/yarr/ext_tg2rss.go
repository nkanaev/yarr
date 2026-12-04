//go:build tg2rss

package main

import (
	"github.com/lhg/tg2rss"
	"github.com/nkanaev/yarr/src/ext"
)

// Built with `-tags tg2rss`: run tg2rss inside this process and serve it on
// yarr's own port under /ext/tg2rss/ (behind yarr's login; yarr's crawler is
// let in with a per-process token). Subscribe to
//
//	http://127.0.0.1:<yarr port>/ext/tg2rss/rss/tg/<channel>
//
// Env: TG2RSS_RULES, TG2RSS_DNS, TG2RSS_PUBLIC_URL (public base for image and
// link URLs, e.g. https://news.example.com/ext/tg2rss). Setting TG2RSS_ADDR
// additionally opens a separate listener (legacy behaviour).
func init() {
	cfg := tg2rss.ConfigFromEnv()
	if cfg.Addr == "" {
		cfg.Addr = tg2rss.OffAddr
	}
	s, err := tg2rss.New(cfg)
	if err != nil {
		panic("tg2rss: " + err.Error())
	}
	ext.Register(s)
}
