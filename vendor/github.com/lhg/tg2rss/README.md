# tg2rss
Turn Telegram channels and cnyes news into RSS feeds.

- Standalone: `go run ./cmd/tg2rss`, then `curl localhost:8000/rss/telegram` or open `/lite/telegram`.
  Env: `TG2RSS_ADDR` (default 127.0.0.1:8000), `TG2RSS_RULES` (default rules.json), `TG2RSS_DNS` (default 1.1.1.1:53 in the standalone binary).
- Library: `s, _ := tg2rss.New(tg2rss.ConfigFromEnv()); s.Run(ctx)` (or `s.Handler()`); no package-level state.
- Build for Android/Termux: `sh scripts/build.sh` (outputs dist/tg2rss-arm64).
