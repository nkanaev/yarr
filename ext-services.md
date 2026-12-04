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
- The feeds (`/rss/...`) sit **behind yarr's login** (when auth is configured). yarr's own crawler is let in with a
  random per-process token, sent only on requests to loopback hosts under the mount path; nothing else knows it.
  Fever/GReader clients (e.g. NetNewsWire) talk to yarr, not to tg2rss, so they are unaffected by this.
- Two paths are **public** (GET/HEAD only, no login): `/lite/...` and `/img`. A service declares such paths with the
  optional `ext.PublicPather` interface (`PublicPaths()`); everything else stays protected. Reason: for Telegram feeds
  the feed's website link is the `/lite/` page, which carries the channel logo as `<link rel="icon">` (pointing at
  `/img`); Fever/GReader apps fetch that page and image without any credentials, and without it show a globe icon.
  This also lets those apps load item pictures. The cost: anyone who can reach yarr's port can read public Telegram/cnyes
  content through `/lite/<source>/<id>` and the allowlisted image proxy, so keep the port local (the default) or put it
  behind a tunnel/proxy you trust; `TG2RSS_CACHE_SIZE` bounds the memory this can use.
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
| `TG2RSS_DNS` | resolver override for the *standalone* tg2rss binary only; inside yarr use `YARR_DNS` |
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

### Debugging mounted-service requests (`YARR_LOG_EXT=1`)
Set `YARR_LOG_EXT=1` to log one line per request to a mounted service, including ones rejected by the login:

    ext: GET /ext/tg2rss/lite/tg/foo -> 200 (public, 5120B) ua="Mozilla/5.0 ..." from 127.0.0.1:53211

The outcome in parentheses is `token` (yarr's crawler), `public`, `authed`, `open` (no login configured) or `denied`.
Off by default. Useful to see what a feed reader (e.g. NetNewsWire fetching icons) really requests.

### Known limitations
- Feed URLs stored in yarr include yarr's address/port and `-base`; if you change them, edit the feeds
  (or export OPML, find/replace, re-import).
- Image URLs in feed items are absolute and built from the host yarr used when it fetched the feed (normally
  `http://127.0.0.1:<port>/ext/tg2rss/img?url=…`), so they only load on the machine running yarr; to read from another
  device or through a tunnel set `TG2RSS_PUBLIC_URL` (e.g. `https://news.example.com/ext/tg2rss`). Feeds already stored
  keep their old links until yarr refetches them.
- tg2rss only extracts plain photos from Telegram posts (not video thumbnails or link previews), and each feed gives
  yarr only its latest 20 items; there is no backfill of older posts.
- Stock `make` targets (`make host`, `linux_arm64`, …) do not include tg2rss; use `host_tg2rss` / `android_dist`, or pass `GO_TAGS="… tg2rss"` yourself.
- Builds embed version `bleeding` unless HEAD is a tag or you pass `VERSION=...` (shown in the User-Agent `Yarr/<version>`).

## Build targets
Extra `make` targets in this fork (all include the `tg2rss` tag and the usual SQLite tags; yarr needs **CGO**,
so every build needs a C compiler or `zig cc`):

| Target | Output | Notes |
|---|---|---|
| `make host_tg2rss` | `out/yarr` | native build (macOS/Linux) |
| `make android_arm64` | `out/android_arm64/yarr` | static arm64 binary, cross-compiled with `zig cc` |
| `make android_dist` | `out/android_arm64/` | the above + `yarrctl.sh` + example `rules.json`, ready to copy to the phone |

Set a version string with `VERSION=1.0-ext` (default is `bleeding` unless HEAD is a git tag; it shows in
`-version` and in the `Yarr/<version>` User-Agent). Stock targets such as `make host` do **not** include tg2rss.
Tests: `go test -short -tags "sqlite_foreign_keys sqlite_json sqlite_fts5" ./...` (Postgres tests need Docker).

## Release build and run (macOS / Linux)
Prerequisites: Go, Node/npm, a C compiler (Xcode command line tools on macOS), and tg2rss checked out next to yarr.

    # 1. get the code
    cd ~/dev/github/lhg/yarr && git checkout feature/ext-services && git pull
    git -C ../tg2rss checkout refactor/embeddable-lib && git -C ../tg2rss pull
    go mod vendor                    # only if tg2rss changed since the last vendoring

    # 2. clean build
    rm -rf out
    rm -f src/assets/bundle/bundle.js src/assets/bundle/bundle.css src/assets/bundle/*.map
    npm ci                           # exact versions from package-lock.json (needs network)
    make host_tg2rss VERSION=1.0-ext
    ./out/yarr -version              # -> 1.0-ext (<git hash>)

    # 3. install it somewhere permanent, with a login
    mkdir -p ~/yarr-app && cp out/yarr etc/yarrctl.sh etc/tg2rss-rules.example.json ~/yarr-app/
    cd ~/yarr-app && mv tg2rss-rules.example.json rules.json
    echo "user:password" > .yarr-auth && chmod 600 .yarr-auth

    # 4. run in the background (settings via env; see yarrctl.sh header)
    env YARR_HOME=$PWD TUNNEL_NAME= GOMEMLIMIT=512MiB sh yarrctl.sh start

(`env VAR=value cmd` works in bash, zsh and fish.) `TUNNEL_NAME=` (empty) disables the cloudflared tunnel, and
`GOMEMLIMIT` is raised from the phone-sized default. On a Mac the system DNS resolver is used.

## Background control (`etc/yarrctl.sh`)
Same script on macOS, Linux and Termux. It keeps `yarr.pid` and `yarr.log` in `$YARR_HOME` (default `~`) and only
ever signals the PID it recorded, so it cannot kill an unrelated yarr.

    sh yarrctl.sh start       # start in background (no-op if already running)
    sh yarrctl.sh status
    sh yarrctl.sh stop        # SIGTERM, waits 10 s, then SIGKILL
    sh yarrctl.sh restart     # stop + start (e.g. after replacing the binary)
    tail -f $YARR_HOME/yarr.log

Defaults (override via environment): `YARR_ADDR=127.0.0.1:7070`, `YARR_REFRESH_RATE=10m`,
`YARR_AUTHFILE=$YARR_HOME/.yarr-auth`, `TG2RSS_RULES=$YARR_HOME/rules.json`, `YARR_DNS=1.1.1.1:53` (only when run inside Termux; otherwise unset),
`GOMEMLIMIT=32MiB`, `GOGC=50`, `TUNNEL_NAME=mynews` (a cloudflared tunnel started alongside if `cloudflared` is installed).
It starts without login (and warns) if the auth file is missing. A stale pid file after a crash or reboot is detected
and replaced. The script does not start at boot; add it to your own login item/launchd job if you want that.

Manual alternative without the script: `nohup ./yarr -db yarr.db >> yarr.log 2>&1 &`; stop with `kill <pid>`.

## DNS override (`YARR_DNS`, Android/Termux)
Termux has no `/etc/resolv.conf`, so Go's built-in resolver cannot reach the LAN gateway's DNS and every fetch fails.
Set `YARR_DNS=1.1.1.1:53` (or just `1.1.1.1`) to make yarr — its feed crawler and tg2rss — query that server over UDP.
It is **off by default** (macOS/Linux/Windows keep the system resolver); `yarrctl.sh` turns it on automatically
only when it detects Termux, and you can override it, e.g. `YARR_DNS=8.8.8.8` or `YARR_DNS=` (empty) to disable.

## Address, port and LAN access
yarr listens on `127.0.0.1:7070` by default (this machine only). Change it with `-addr host:port` or `YARR_ADDR`
(`yarrctl.sh` passes `YARR_ADDR` through):

    env YARR_ADDR=127.0.0.1:7070 sh yarrctl.sh start    # local only (default)
    env YARR_ADDR=0.0.0.0:7070   sh yarrctl.sh start    # reachable from the LAN
    env YARR_ADDR=0.0.0.0:9090   sh yarrctl.sh start    # different port

When exposing it beyond localhost:
- **Bind `0.0.0.0`, not a specific LAN IP.** yarr's crawler fetches tg2rss at `http://127.0.0.1:<port>/ext/tg2rss/...`
  and the internal token is only sent to loopback addresses; if nothing listens on 127.0.0.1 the tg2rss feeds fail.
- **Configure a login first** (`.yarr-auth` / `-auth-file`). Without one, `/ext/tg2rss/` is open to everyone who can
  reach the port. `yarrctl.sh` warns when the auth file is missing.
- **The web UI login may not work over plain `http://<lan-ip>:<port>`:** yarr sets its login cookie as `Secure`, which
  browsers generally keep only on HTTPS or `localhost` (not tested on a LAN). Fever/GReader clients such as NetNewsWire
  use their own credentials and are unaffected. For browser access, use yarr's TLS options (`-cert-file`, `-key-file`)
  or a reverse proxy/tunnel.
- **Feed URLs contain the port.** If you change it, edit the stored feeds (or export OPML, find/replace, re-import).
  Keep the host as `127.0.0.1` in those URLs even when listening on `0.0.0.0`; with a LAN IP the token is not sent and
  the feeds get 401.

## Android phone (arm64, Termux)
Target device: ZTE phone with a Dimensity 7-series SoC (not yet run on the device). Build on the Mac with `zig`
(static musl binary, the same kind as yarr's official `linux_arm64` release):

    brew install zig                 # once
    make android_dist VERSION=1.0-ext
    file out/android_arm64/yarr      # expect: ELF 64-bit LSB executable, ARM aarch64
    ls out/android_arm64             # yarr  yarrctl.sh  rules.json

Copy the folder to the phone, e.g. over SSH (Termux: `pkg install openssh`, run `sshd`, `passwd`) or with adb:

    scp -P 8022 out/android_arm64/* <phone-ip>:~/
    # or: adb push out/android_arm64/. /sdcard/Download/yarr/   then, in Termux: cp /sdcard/Download/yarr/* ~/

In Termux (use the F-Droid/GitHub build; the Play Store build cannot exec binaries from home):

    pkg install cloudflared          # only if you use the tunnel
    cd ~ && chmod +x yarr yarrctl.sh
    cp yarr.db yarr.db.bak           # if you have existing data, back it up first
    echo "user:password" > .yarr-auth && chmod 600 .yarr-auth
    sh yarrctl.sh start              # background, with wake-lock; add TUNNEL_NAME= to skip the tunnel
    sh yarrctl.sh status

Stop/restart/replace the binary:

    sh yarrctl.sh stop
    sh yarrctl.sh restart            # after copying a new ~/yarr over the old one
    tail -f ~/yarr.log

Notes:
- `yarrctl.sh start` acquires `termux-wake-lock` (and `stop` releases it) so Android doesn't suspend the process;
  also exempt Termux from battery optimisation in Android settings, or it may be killed in the background.
- Termux sessions don't survive a phone reboot: re-run `sh yarrctl.sh start` (or install the Termux:Boot add-on and
  call it from `~/.termux/boot/`).
- Feeds that pointed at the old standalone tg2rss (`http://127.0.0.1:8000/rss/...`) must be changed to
  `http://127.0.0.1:7070/ext/tg2rss/rss/...` (edit in yarr, or export OPML, find/replace, re-import).
- Fallback if the static binary misbehaves: build natively in Termux
  (`pkg install golang clang git`; copy the yarr folder including `vendor/` and `src/assets/bundle/`):
  `CGO_ENABLED=1 go build -tags "sqlite_foreign_keys sqlite_json sqlite_fts5 tg2rss" -o yarr ./cmd/yarr`

## Windows
Not tested yet. Needs Node and Go.

**A. Cross-compile from macOS/Linux with zig** (yarr's own target, add the tag):

    make windows_amd64 GO_TAGS="sqlite_foreign_keys sqlite_json sqlite_fts5 tg2rss"    # -> out/windows_amd64/yarr.exe

**B. Native build (PowerShell)** with a MinGW-w64 gcc on PATH (e.g. MSYS2 `mingw-w64-x86_64-gcc`):

    npm ci; npm run build -- --minify
    $env:CGO_ENABLED = "1"
    go build -tags "sqlite_foreign_keys sqlite_json sqlite_fts5 tg2rss" -ldflags="-s -w" -o out\yarr.exe .\cmd\yarr

Run: `"user:password" | Out-File -Encoding ascii yarr-auth; $env:YARR_AUTHFILE = "yarr-auth"; .\out\yarr.exe -db yarr.db -refresh-rate 10m`.
`yarrctl.sh` is for Unix shells; on Windows run it in a terminal, as a scheduled task, or as a service wrapper of your choice.

## Verification status
macOS: clean build (`rm -rf out` + bundle, `make host_tg2rss VERSION=1.0-ext`), `yarrctl.sh` start / repeated start /
status / restart / stale-pid recovery / stop, login required on `/ext/tg2rss/rss/`, `/lite/` and `/img` readable without login, 10 m auto-refresh active — all run.
Not run yet: the `zig` cross-compiles (`make android_dist` was only dry-run with `make -n`), the Termux steps on the phone,
and everything on Windows.
