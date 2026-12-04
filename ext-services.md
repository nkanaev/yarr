# Extension services (fork feature) — running tg2rss inside yarr

This fork can run optional background services **inside the yarr process**, as supervised
goroutines, so a phone (or any small box) needs only one process and one port.
The first (and currently only) service is **tg2rss**, which turns Telegram channels and
cnyes.com news into RSS feeds for yarr to subscribe to.

Stock behaviour is unchanged unless you build with `-tags tg2rss`.

## How it fits together

| Piece | Where | Role |
|---|---|---|
| `src/ext` | this repo | `Service` / `HTTPService` interfaces, supervisor (panic recovery, restart with backoff), per-process token, auth guard |
| `src/server/routes.go` | this repo | mounts every registered `HTTPService` on yarr's mux (a loop; no-op when none registered) |
| `cmd/yarr/main.go` | this repo | starts services next to the server; adds a client middleware that sends the token to loopback mount URLs only |
| `cmd/yarr/ext_tg2rss.go` | this repo, build tag `tg2rss` | registers tg2rss |
| **tg2rss** | **separate repo/module** `github.com/lhg/tg2rss` | the service itself |

### The tg2rss dependency
- Module: `github.com/lhg/tg2rss`, branch `refactor/embeddable-lib` (local checkout, not yet published).
- `go.mod` pins it with `replace github.com/lhg/tg2rss => ../tg2rss`, so **tg2rss must be checked out
  as a sibling directory of yarr**:

      ~/dev/github/lhg/yarr     (branch feature/ext-services)
      ~/dev/github/lhg/tg2rss   (branch refactor/embeddable-lib)

- yarr builds from the vendored copy in `vendor/github.com/lhg/tg2rss`, so a plain build does not
  even need the sibling directory. **After any change in tg2rss, refresh the copy:**

      cd yarr && go mod vendor

- To publish the fork: push tg2rss to a git remote, replace the `replace` line with a real
  `require github.com/lhg/tg2rss vX.Y.Z` (or a pseudo-version), and re-run `go mod vendor`.

### Runtime behaviour
- tg2rss is served on **yarr's own port** under `/ext/tg2rss/` (with `-base /news`: `/news/ext/tg2rss/`).
  It opens no listener of its own unless `TG2RSS_ADDR` is set.
- It sits **behind yarr's login** (when auth is configured). yarr's own crawler is let in with a random
  per-process token, sent only on requests to loopback hosts under the mount path; nothing else knows it.
  Fever/GReader clients (e.g. NetNewsWire) are unaffected: they talk to yarr, not to tg2rss.
- Subscribe in yarr to:

      http://127.0.0.1:<yarr port>/ext/tg2rss/rss/tg/<telegram channel>
      http://127.0.0.1:<yarr port>/ext/tg2rss/rss/cnyes/<category, e.g. us_stock>

  (There is also a lightweight HTML view at `/ext/tg2rss/lite/tg/<channel>`.)
- A failing or panicking service is logged and restarted with exponential backoff (1s → 1min);
  it cannot take yarr down.

### Configuration (environment variables)
| Variable | Meaning |
|---|---|
| `TG2RSS_RULES` | path to a `rules.json` (block/alert regex rules; missing file is fine) |
| `TG2RSS_DNS` | optional resolver override, e.g. `1.1.1.1:53` (needed on Android/Termux, which has no `resolv.conf`) |
| `TG2RSS_PUBLIC_URL` | public base for image/link URLs inside feeds, e.g. `https://news.example.com/ext/tg2rss` — set it if you read yarr through a tunnel/reverse proxy |
| `TG2RSS_CACHE_SIZE` | max number of cached feeds, one entry per `tg/<channel>` or `cnyes/<category>` across all feeds (default 256; oldest evicted first) |
| `TG2RSS_ADDR` | optional: also open a separate listener (legacy standalone behaviour) |

### Automatic refresh (`-refresh-rate`)
yarr's auto-refresh is **off by default** (setting `0`); tg2rss never polls on its own, it only fetches when yarr
asks for a feed. Set the interval at start-up instead of in the UI:

    ./yarr -refresh-rate 10m          # or: YARR_REFRESH_RATE=10m   ("1h", "0" = off)

Whole minutes only. When given, it **overrides and persists** the value saved in the UI on every start
(UI changes are overwritten at the next restart); when omitted, the saved setting is used as before.
tg2rss caches each feed for 2 minutes, so intervals below that gain nothing.

### Known limitations
- Feed URLs stored in yarr include yarr's address/port and `-base`; if you change them, edit the feeds
  (or export OPML, find/replace, re-import).
- Image URLs in feed items are absolute and point at the mount (`.../ext/tg2rss/img?url=…`), which needs
  the yarr login. Inside yarr's web UI this works; in Fever/GReader clients such as NetNewsWire images
  will likely return 401 (not yet changed; the proxy only fetches an allowlist of Telegram/cnyes hosts).
- The `make` targets default to `GO_TAGS` without `tg2rss`; always pass the tags below.
- `make host` embeds version `bleeding` unless HEAD is a tag (shown in the User-Agent `Yarr/bleeding`).

## Common tags
    TAGS="sqlite_foreign_keys sqlite_json sqlite_fts5 tg2rss"

yarr needs **CGO** (SQLite), so every build needs a C toolchain or `zig cc`.
Tests: `go test -short -tags "sqlite_foreign_keys sqlite_json sqlite_fts5" ./...` (the Postgres tests need Docker).

---

## macOS (host build)
Prerequisites: Go, Node/npm, Xcode command line tools.

    cd yarr
    npm install                      # first time only
    make host GO_TAGS="sqlite_foreign_keys sqlite_json sqlite_fts5 tg2rss"
    # -> out/yarr  (~15 MB; the `ld: ignoring duplicate libraries '-lm'` warning is harmless)

Run (login enabled, throwaway database):

    echo "u:p" > /tmp/yarr-auth
    env YARR_ADDR=127.0.0.1:7070 YARR_AUTHFILE=/tmp/yarr-auth ./out/yarr -db /tmp/yarr-test.db

Checks (replace `<channel>` with a real channel name, e.g. `durov`):

    curl -s -o /dev/null -w "%{http_code}\n" localhost:7070/ext/tg2rss/rss/cnyes/us_stock   # 401
    curl -s -c /tmp/cj -o /dev/null -d "username=u&password=p" localhost:7070/login
    curl -s -b /tmp/cj localhost:7070/ext/tg2rss/rss/cnyes/us_stock | head -c 400            # RSS XML

Then open http://127.0.0.1:7070, log in, and add `http://127.0.0.1:7070/ext/tg2rss/rss/tg/<channel>`.
Without `YARR_AUTHFILE` there is no login and the mount is open too.

## Windows
Not tested yet. Two routes; both need Node (for the JS bundle) and Go.

**A. Cross-compile from macOS/Linux with zig** (uses yarr's own makefile target):

    brew install zig
    make windows_amd64 GO_TAGS="sqlite_foreign_keys sqlite_json sqlite_fts5 tg2rss"
    # -> out/windows_amd64/yarr.exe   (windows_arm64 for ARM)

**B. Native build on Windows** (PowerShell). Install Go, Node and a MinGW-w64 gcc (e.g. MSYS2 `mingw-w64-x86_64-gcc`, on PATH):

    cd yarr
    npm install
    npm run build -- --minify
    $env:CGO_ENABLED = "1"
    go build -tags "sqlite_foreign_keys sqlite_json sqlite_fts5 tg2rss" -ldflags="-s -w" -o out\yarr.exe .\cmd\yarr

Run (PowerShell):

    "u:p" | Out-File -Encoding ascii $env:TEMP\yarr-auth
    $env:YARR_ADDR = "127.0.0.1:7070"; $env:YARR_AUTHFILE = "$env:TEMP\yarr-auth"
    .\out\yarr.exe -db $env:TEMP\yarr-test.db

Use `curl.exe` (not the PowerShell `curl` alias) for the checks above. Optional env vars (`TG2RSS_RULES`, …) are set
the same way with `$env:NAME = "value"`. The `-tags gui` tray build (`windows_amd64_gui`) works the same way: add `tg2rss` to `GO_TAGS`.

## Android phone (arm64, Termux) — single process
Target device: ZTE phone with a Dimensity 7-series SoC (not yet run on the device). Cross-compile on the Mac with zig into a static musl
binary (the same kind as yarr's official `linux_arm64` release):

    brew install zig
    make linux_arm64 GO_TAGS="sqlite_foreign_keys sqlite_json sqlite_fts5 tg2rss"
    file out/linux_arm64/yarr        # expect: ELF 64-bit LSB executable, ARM aarch64

Copy to the phone (Termux: `pkg install openssh`, run `sshd`; or use `adb push`):

    scp -P 8022 out/linux_arm64/yarr <phone>:~/
    scp -P 8022 ../tg2rss/rules.json ../tg2rss/scripts/start-yarr-embedded.sh <phone>:~/

In Termux:

    chmod +x ~/yarr ~/start-yarr-embedded.sh
    cp ~/yarr.db ~/yarr.db.bak       # back up existing data first
    sh ~/start-yarr-embedded.sh

- `start-yarr-embedded.sh` (in the tg2rss repo) starts yarr with tg2rss inside it, plus `cloudflared`.
  It expects `~/.yarr-auth` (`user:pass`), and sets `TG2RSS_RULES`, `TG2RSS_DNS=1.1.1.1:53`,
  `GOMEMLIMIT=32MiB`, `GOGC=50` (the memory limit is a starting guess — tune it).
- There is no separate tg2rss process any more. Feeds that pointed at `http://127.0.0.1:8000/rss/...` must be
  changed to `http://127.0.0.1:7070/ext/tg2rss/rss/...`.
- Use the F-Droid/GitHub build of Termux (the Play Store build cannot exec binaries from home).
- Fallback if the static binary misbehaves: build natively in Termux
  (`pkg install golang clang git`; copy the yarr folder including `vendor/` and `src/assets/bundle/`):

      CGO_ENABLED=1 go build -tags "sqlite_foreign_keys sqlite_json sqlite_fts5 tg2rss" -o yarr ./cmd/yarr

Verification status: macOS host build and run verified; the zig cross-compiles (Android, Windows) and the native
Windows route have not been run yet.
