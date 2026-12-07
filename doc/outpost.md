# running yarr under outpost

yarr conforms to the [Outpost service spec](outpost-service-spec.md) (a
vendored copy; the header says which Outpost commit it came from): it listens on
one loopback TCP port in plain HTTP, serves a cheap unauthenticated healthcheck
at `GET /up`, takes all of its configuration from flags and environment
variables, keeps every byte of persistent state in one directory, runs in the
foreground, exits on SIGTERM within a second, steps aside for Outpost's login
gateway, and publishes releases `outpost add` and `outpost update` can install.

A ready-to-edit manifest lives in [`etc/outpost/yarr.toml`](../etc/outpost/yarr.toml).
For `outpost add sroberts/yarr`, each release also attaches
[`outpost.toml`](../outpost.toml), which sets yarr's title and description in the
manifest Outpost generates.

## the port

yarr learns its port from, in order of precedence:

1. `--addr host:port` — a full address, when you need something other than
   loopback (a container, say)
2. `--port N` — binds `127.0.0.1:N`
3. `$OUTPOST_PORT` — binds `127.0.0.1:$OUTPOST_PORT`
4. `$YARR_ADDR`
5. `127.0.0.1:7070`

Passing both `--addr` and `--port` with different ports is an error rather than
a silent choice: listening on a port Outpost is not probing would get yarr
restarted forever. `--port 0` is rejected for the same reason — Outpost has to
know the port in advance, so yarr never picks one dynamically.

## storage

When `$OUTPOST_STORAGE_DIR` is set, the database is `$OUTPOST_STORAGE_DIR/yarr.db`
and SQLite's `-wal`/`-shm` companions sit beside it. That is the whole of yarr's
persistent state, so `outpost backup` and `outpost restore` capture everything.

`$OUTPOST_STORAGE_DIR` outranks `$YARR_DB` — a manifest cannot accidentally send
state somewhere that is not backed up. An explicit `--db` still wins, but yarr
logs a warning if it points outside the storage directory.

A restore replaces the directory wholesale. yarr caches nothing about it between
runs: it re-reads the schema version from the database on every start and
migrates forward if the restored copy is older.

## health

`GET /up` returns:

- `503 STARTING` while yarr is binding the port and doing its startup work
  (loading settings, starting the feed cleaner, kicking off the first refresh)
- `200 OK` once it can serve real traffic

It does no I/O and takes no locks, so it costs nothing to probe every 3 seconds,
and it answers in well under a millisecond. It deliberately does **not** ping
the database: a restart cannot fix a broken database, it only discards a working
process. `/up` is never auth-gated, even when `--auth` is set.

Under `--base`, the healthcheck moves with everything else -- `--base reader`
puts it at `/reader/up` -- so set `healthcheck` in the manifest to match, or
Outpost will probe a path that does not exist and restart yarr forever.

Database migrations run before the port is bound, so a first start against an
empty storage directory refuses connections for a moment before answering `503`.
That is what `start_grace_seconds` is for; the default 30s is ample for yarr's
migrations, but raise it if you are restoring a very large database.

## shutdown

SIGTERM (or SIGINT) makes yarr stop reporting healthy, drain in-flight HTTP
requests for up to 8 seconds, stop the auto-refresh ticker, and close the
database — which checkpoints the WAL — before exiting 0. That fits inside
Outpost's 10 second SIGKILL deadline with headroom.

Any unrecoverable startup failure — an unbindable port, an unreadable database,
a malformed `$OUTPOST_PORT` — exits non-zero, so Outpost's `on-failure` policy
restarts yarr with backoff instead of leaving it down.

## logging

yarr writes one JSON object per line, unbuffered and with no ANSI escapes,
with the level under `level` and the message under `msg` (spec §7), so
`outpost logs yarr` can filter by level:

```
{"time":"…","level":"WARN","source":"main.go:181","msg":"$YARR_ADDR (127.0.0.1:9) disagrees with $OUTPOST_PORT (7314), using $OUTPOST_PORT"}
```

`source` is the file and line that logged it. Trouble goes to stderr: `WARN`
and `ERROR` lines there, everything else (`INFO`) on stdout. A fatal startup
error is an `ERROR` line on stderr followed by a non-zero exit. Do not pass
`--log-file` under Outpost: it sends both streams into a file Outpost neither
captures nor rotates. yarr warns if you do.

## behind the login gateway

When Outpost's login gateway fronts yarr it sets `OUTPOST_AUTH=gateway`, and
every request has been signed in before it arrives. yarr then:

- **presents no login of its own.** `--auth`, `--auth-file` and `$YARR_AUTH`
  are ignored (yarr logs that it is ignoring them), so you sign in once, to
  Outpost. Only while yarr listens on loopback, as Outpost runs it: bound
  beyond loopback, requests needn't pass through the gateway, so yarr keeps
  its own login and logs a warning. That includes `/mcp`: an MCP client gets in with an Outpost access
  token (`outpost token create`), which the gateway checks and strips.
- **verifies the gateway's identity token.** yarr's port is on loopback, but
  the gateway isn't the only thing on the machine: any other process could
  connect to it directly. So every request but the `/up` healthcheck must carry
  a valid `X-Outpost-Identity`: an EdDSA JWT signed by a key from
  `$OUTPOST_JWKS_URL`, issued by `$OUTPOST_ISSUER`, unexpired, and minted for
  yarr: its `svc` claim must be `$OUTPOST_SERVICE`. Anything else gets `401`,
  or `503` if yarr can't fetch the keys at all. Outpost sets `OUTPOST_ISSUER`
  and `OUTPOST_JWKS_URL` alongside `OUTPOST_AUTH=gateway`, and
  `OUTPOST_SERVICE` always; if any of the three is missing, yarr refuses to
  start. Keys are
  cached for five minutes and refetched when a token names a new one. While
  the gateway is unreachable, a cached key keeps working for up to a day after
  the last successful fetch (Outpost's grace for a retired key); after that,
  requests get `503` until the keys can be fetched again. If you set
  `public_paths` in the manifest, yarr still refuses those requests, because
  they carry no identity.
- **checks which service the token is for.** The gateway signs the token for
  every service with the same keys, so a valid signature alone would let a
  sibling service replay the token the gateway handed it (each lasts 60
  seconds) at yarr's port. The `svc` check stops that: a token minted for
  another service, or naming none, gets `401`. The token's `aud`, the host the
  request came to, is not compared with the request's `Host`, which the caller
  chooses and so proves nothing, and needn't be: yarr can't know every name
  it is served at (Tailscale renames a node whose name is taken), which is
  why `svc` is there. `$YARR_OUTPOST_HOSTS`, if you set it to a
  comma-separated list of names (`yarr.tail.ts.net,yarr-1.tail.ts.net`), adds
  a check that `aud` is one of them on top of `svc`; a rename then locks you
  out until you add the new name, so most setups should leave it unset.
- **refuses cross-origin writes.** Every app behind one gateway shares a site,
  and the gateway adds your identity to whatever reaches it, so a page on a
  sibling app could otherwise change yarr's state as you. Any request other
  than `GET`/`HEAD`/`OPTIONS` whose `Origin` (or `Referer`) names another host
  gets `403`. Requests with neither header -- Fever clients, MCP clients, curl
  with an Outpost token -- aren't from a browser and pass. A Fever `mark`
  must be a `POST`, so a cross-site link can't mark items as a `GET`. The check matches
  `Host` or `X-Forwarded-Host`, both of which the gateway sets to yarr's own
  name, so a renamed node (`yarr-1`) still works.
- **offers Outpost's sign-out.** The ⋯ menu gains "Sign out of Outpost", a
  same-origin `POST` to the `sign_out.url` in `/.outpost/frame.json`
  (`/.outpost/logout` when the frame can't be read), which ends the whole
  Outpost login. Above it the menu names who is signed in.
- **links home to the portal** (spec §18, "Linking back to the portal"). The
  page reads `/.outpost/frame.json` and puts a link to `portal.url`, labelled
  with `portal.name`, at the start of the sidebar's bar; on a phone yarr's
  name stands beside it and the rest stays in the ⋯ menu. With no frame (the
  gateway off, a 404, or a portal URL that isn't http(s)) there is no link,
  and with `user` and `sign_out` null there is no user and no sign-out.

yarr checks that `X-Outpost-Identity` is valid but ignores who it names: it
is a single-user app, so who is calling changes nothing. Its session cookie is named `auth`, clear of the gateway's
`outpost` / `__Host-outpost`, and it serves nothing under `/.outpost/`.

Without the gateway none of this applies: yarr's own login works as before,
and with no login set, tailnet membership is the boundary.

## the Outpost theme

Spec §18. Behind the gateway, Settings > Theme gains an **Outpost** choice beside Auto, Light and
Dark. A reader who has never saved a theme gets it by default behind the
gateway, so yarr matches the portal from the start; any saved choice, an
explicit Auto included, is kept.

- **The stylesheet is linked only behind the gateway.** `index.html` links
  `/.outpost/theme.css` only when `OUTPOST_AUTH=gateway`. Without the gateway
  there is nothing at that path, and yarr makes no request for it.
- **It is gated on `[data-outpost]`.** Every mapping in `app.css` is keyed on
  `body[data-outpost]`. yarr sets that attribute only when the Outpost theme
  is chosen *and* its tokens are actually on the page (`--op-bg` is set),
  both before first paint and on every theme change. With the gateway off,
  the stylesheet unreachable, or the offline shell showing, the attribute is
  absent and yarr looks exactly as it does without Outpost. Settings says
  so when Outpost is chosen but not served.
- **The rendition comes from `color-scheme`.** yarr reads the computed
  `color-scheme` on `:root` that the stylesheet sets. `dark` or `light` is the
  rendition in force. `light dark` means the mode is `auto`, so yarr follows
  `prefers-color-scheme` and switches when the device does. The body's
  `theme-light`/`theme-dark` class names the result, so derivations that
  depend on the scheme (tint strength, shadows) follow it, and the browser's
  `theme-color` takes `--op-bg`.
- **The theme wins.** The theme sets the palette, `--op-font-sans` and
  `--op-font-mono`, and `--op-radius`. The list and reader sit on `--op-bg`,
  and the sidebar and dialogs on `--op-surface`. The primary action is ink
  (`--op-text` with an `--op-bg` label). Focus, the caret and the selection
  take `--op-focus`. Errors take `--op-danger-ink`. The filing colour gives
  way to `--op-accent`. Key caps are `--op-surface-raised` with `--op-text`,
  and the Instapaper pill takes the accent. The offline strip is `--op-warn`
  with an `--op-bg` label, which clears AA in every preset. The reading font
  under the theme is kept separately from the one for yarr's own themes.
- **Borders, shadows, focus, motion and icons** come from the theme too,
  mapped in `app.css` under the same gate. Rules and a floating layer's
  rim take `--op-border-width`; a control's or field's edge never drops
  under 1px. A raised control takes `--op-shadow-1`; the menus, the dialogs
  and the palette take `--op-shadow-2` on a rim in `--op-layer-edge` (the
  rule on an older Outpost), so they stand
  off in a flat theme. The dialog scrim is `--op-overlay`. Focus is an
  outline of `--op-focus-width` offset by `--op-focus-offset` (inset where a
  container would crop it, and kept to the room a toolbar has). Hovers take
  `--op-duration-fast`, things entering and leaving `--op-duration`, both on
  `--op-ease`. Icons are sized by `--op-icon-size` and stroked with
  `--op-icon-stroke`, `--op-icon-join` and `--op-icon-cap`. A theme without
  these tokens leaves each at yarr's own value.
- **Left unmapped.** The toast, the swipe-undo pill and the sync chip stay
  yarr's near-black in every theme, because their contrast is measured
  against yarr's own values. The one exception is the sync chip's focus
  ring, which takes `--op-focus` (it clears 3:1 on the chip in every
  preset). The triage card's swipe keeps yarr's own timing, since its
  script waits that long before moving on, and the filled star and dot
  stay filled: they mark state (starred, unread), not an action.
- **Reduced motion.** Besides the theme's durations going to 0ms, yarr's
  own keyframes stop under `prefers-reduced-motion: reduce` (or Settings >
  Motion: Reduced), and keyboard scrolling in the reader jumps instead of
  gliding.

## what doesn't apply

- **§15 AI models and §17 push notifications.** yarr doesn't use either, and
  ignores `OUTPOST_AI_URL` / `OUTPOST_AI_TOKEN` if they are set.
- **Webhooks.** yarr receives none, so it has nothing to put on a public path
  and no signatures to verify.
- **Making `/fever` public doesn't open it.** A request on a `public_paths`
  entry carries no identity token, and behind the gateway yarr refuses every
  request without one (`401`), Fever included. Listing `/fever` there gets a
  Fever client nothing.

## secrets

A manifest is a plaintext file, and everything in its `env` table lands in the
process environment. Prefer an Outpost secret (`outpost secret set`), which
reaches yarr as an environment variable without ever being in the manifest:

```sh
outpost secret set secret-key-base --service yarr   # becomes SECRET_KEY_BASE
```

Behind the login gateway yarr needs no login secrets at all. Without it, yarr
can also take both of its secrets from a file, so the manifest holds only a
path:

| Secret | From a file | From the environment |
|---|---|---|
| Login credentials | `--auth-file` / `$YARR_AUTHFILE` | `--auth` / `$YARR_AUTH` |
| Session signing key | `--secret-key-file` / `$YARR_SECRET_KEY_FILE` | `$SECRET_KEY_BASE` |

The file wins when both are given. Keep the files inside the storage directory
so a backup carries them and a restore puts them back; an unreadable or empty
one is a startup failure rather than a silent fallback, because signing sessions
with an empty key is worse than not starting.

```toml
args = [
  "--port", "8090",
  "--auth-file", "/home/you/.outpost/data/yarr/auth",
  "--secret-key-file", "/home/you/.outpost/data/yarr/session.key",
]
```

### the Instapaper access token

Saving to Instapaper uses API v2 with an access token (generate one under
Instapaper's developer applications; it is shown only once). Enter it in
Settings, or hand it to yarr as `$YARR_INSTAPAPER_TOKEN` -- environment only,
never a flag, so it stays out of `ps`. Under Outpost, make it a secret rather
than a manifest `env` entry:

```sh
outpost secret set yarr-instapaper-token --service yarr   # prompts; becomes YARR_INSTAPAPER_TOKEN
```

A token saved in Settings takes priority over the environment's, so you can
override the secret from the UI; remove it there and yarr falls back to
`$YARR_INSTAPAPER_TOKEN`. Settings notes when the environment has one. Rotating the secret restarts yarr with the new
value. Neither the token nor the legacy Instapaper password is ever sent to the
browser or returned by `GET /api/settings`.

## releases

Each `vX.Ys` release attaches a zip per platform (`yarr_<goos>_<goarch>.zip`,
plus `_gui` variants of the macOS and Windows builds), a
`SHA256SUMS` that `outpost add` and `outpost update` verify against, and
`outpost.toml`. The release is created as a draft and published only once every
platform's zip is attached, because `outpost update` installs the latest
*published* release: if one platform's build fails (macOS runners are the usual
suspect), the release waits as a draft with what did build until the failed job
is re-run.

`outpost.toml` declares no `args`: yarr takes its port from `$OUTPOST_PORT`,
which every manifest `outpost add` writes, so there is nothing to keep
compatible across releases. Database migrations run before the port is bound,
and a failed one exits non-zero, so `outpost update` rolls the binary back
before yarr ever reports healthy.

## describing itself

Spec §9 is optional and forward-looking. yarr covers both halves.

`GET /v1/openapi.json` returns a hand-written OpenAPI 3.1 document covering the
`/api/*` JSON API, OPML import/export, the reader-view page crawl, and `/up`.
It is reachable without authentication -- it is a schema, not data -- so a
generator can fetch it from a supervised instance. It describes the handlers'
real behaviour, including the places where yarr answers 200 or 400 where you
would expect something else; a test walks every documented path through the
router so the document cannot drift without CI noticing. `info.version` carries
the running release, stamped at startup rather than written into the file.

`POST /mcp` serves the Model Context Protocol, documented in [mcp.md](mcp.md).
It authenticates with a bearer token rather than the session cookie, so an MCP
client can actually use it, and it sits in the auth middleware's public list for
that reason.

Two guards sit in front of it, both aimed at the browser:

- **Origin** is checked against `Host`, with loopback allowed. Non-browser MCP
  clients send no `Origin` and pass through untouched.
- **A browser must send a JSON content type.** Bearer auth is skipped entirely
  when no credentials are configured -- the default, and the usual tailnet
  posture -- so without this a page open on any other localhost port could POST
  a `text/plain` body and call `delete_folder` or `mark_all_read`. A port is not
  part of a "site", so the browser treats that as same-site, and `text/plain`
  makes it a CORS simple request with no preflight. Requiring JSON forces the
  preflight, which this endpoint answers with no CORS headers at all. Only
  requests carrying an `Origin` are held to it: CSRF needs a browser riding
  ambient authority, and a browser always sends `Origin` on a POST.

Running without `--auth` still leaves every MCP tool open to anything that can
reach the port, which is the same posture `/api/*` already has. On a tailnet
that is the intended boundary; anywhere else, set credentials.
