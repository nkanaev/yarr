# tg2rss
Turn Telegram channels and cnyes news into RSS feeds.

- Standalone: `go run ./cmd/tg2rss`, then `curl localhost:8000/rss/telegram` or open `/lite/telegram`.
  Env: `TG2RSS_ADDR` (default 127.0.0.1:8000), `TG2RSS_RULES` (default rules.json), `TG2RSS_DNS` (default 1.1.1.1:53 in the standalone binary), `TG2RSS_CACHE_SIZE` (max cached feeds, default 256).
- Library: `s, _ := tg2rss.New(tg2rss.ConfigFromEnv()); s.Run(ctx)` (or `s.Handler()`); no package-level state.
- Build for Android/Termux: `sh scripts/build.sh` (outputs dist/tg2rss-arm64).
- Inside yarr (single process, single port): see docs/yarr-embedded.md (points to the yarr fork docs).
