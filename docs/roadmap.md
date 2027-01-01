# Roadmap

Milestones, roughly in order. Each one ends with a working, demonstrable thing — no half-states.

> **Current status (2026-06-14): M6 (Calendar) shipped + deployed; M6.5
> (two-line titles) live; M7 (rolling month tile + layout swap) code-complete.**
> The agenda renders from the real Google Calendar secret iCal feed and titles
> wrap to two lines / strip unrenderable glyphs (M6.5, deployed + verified). The
> grid was rearranged (M7.3, deployed + verified): **calendar on top** (month
> grid top-left, agenda top-right), **weather on the bottom** (today
> bottom-left, forecast bottom-right); the header shows the current temperature
> after the date, plus a light "updated HH:MM" refresh time (M7.4). **All of M7
> is deployed + verified on the panel (2026-06-14); now soaking.**
>
> **M4.6 (battery/mount) is deferred** — deprioritized by the operator
> (2026-06-14); it's hardware-led and not blocking. The rest of M4 is done (D15
> cadence live, M4.4 healthcheck shipped).
>
> **Next coding milestone: not yet chosen** — pick from the post-M4 ideas after
> M7 is verified on the panel.

## M0 — Repo bootstrap ✅

- [x] Local git repo
- [x] Initial docs (`device.md`, `architecture.md`, `decisions.md`, `client.md`, `server.md`, `roadmap.md`)
- [x] README

## M1 — Client display pipeline (no real server yet) ✅

Goal: a static PNG, served from any HTTP source, ends up on the Kindle panel via cron.

- [x] SSH into the Kindle, answer the open questions in [device.md](device.md) — see [recon 2026-05-25](recon/2026-05-25-first-ssh.md)
- [x] Confirm `eips` flags and writable paths
- [x] Write `client/refresh.sh` and install it to `/mnt/us/dashboard/`
- [x] Stand up a cron entry (`* * * * *` for dev) — busybox crond auto-picks up the new entry
- [x] Test with a 600×800 grayscale PNG served from the Mac (`python3 -m http.server 8765`)
- [ ] Verify the cron survives a Kindle reboot (deferred — low risk, easy to test later)

**Definition of done met:** image visibly drawn on the Kindle, refreshed once per minute by cron with `ok` log lines, served from the Mac at `10.0.0.184:8765`.

Open items deferred to post-M2 (don't block progress):
- Suppress reader UI / lock screen overlay during refresh (leading candidate: linkss screensaver pipeline in "last screen" mode, see [architecture.md](architecture.md)).
- Battery / wake-from-sleep behavior under cron-driven refresh. **Observed during M2:** after ~30 min idle the Kindle enters deep sleep — Wi-Fi drops, cron either doesn't fire or fires with no network, ssh unreachable until a button tap. So the dashboard currently only refreshes while the device is "awake". The BatteryStatus extension may help us inspect this; ultimately the linkss "last screen" path will sidestep it entirely.

## M2 — Minimal Go server returning a static dashboard

- [x] `server/main.go` with `GET /dashboard.png` returning a generated 600×800 grayscale PNG (title, timestamp, grayscale ramp). `GET /healthz` for container healthchecks.
- [x] `go.mod` + stdlib + `golang.org/x/image/font/basicfont` (Go-team-maintained, tiny built-in bitmap font; nicer TTF lands in M3)
- [x] `Dockerfile` (multi-stage, `FROM scratch`, non-root `USER 65534`, static stripped binary, ~8MB image)
- [x] Local end-to-end: Mac runs the binary on port 8765, kindle cron pulls and `eips`-renders the Go image (confirmed visually on the panel)
- [x] CI: `.github/workflows/ci.yml` — go vet, golangci-lint, go test -race, go build, shellcheck on `client/*.sh`
- [x] Release: `.github/workflows/release.yml` — builds and pushes `ghcr.io/daltonbr/kindle-dashboard:latest` + `:sha-<short>` on push to main
- [x] Deploy to the operator's Docker host
- [x] Update kindle's `config.env` to point at the deployed server

**Definition of done met. M2 closed.**

## M3 — Weather panel (Open-Meteo)

**Definition of done:** weather information shows on the Kindle and updates within `WEATHER_TTL` of a real-world change. Deployed via GHCR.

Each sub-task below is small enough to land as its own PR; the order matters because later steps depend on earlier ones.

### M3.1 — Open-Meteo client (no UI yet) ✅

- [x] `server/internal/weather/openmeteo.go` — small typed client. One method: `Fetch(ctx, lat, lon) (Forecast, error)`. Uses `net/http` and `encoding/json`; no third-party deps.
- [x] Types pinned to what we actually render: current temp, current conditions code, today's high/low, next 24h hourly temperatures.
- [x] Unit test against a `httptest.Server` returning a canned Open-Meteo response payload (committed `testdata/brighton.json`).

### M3.2 — TTL cache around the client ✅

- [x] `server/internal/weather/cache.go` — thread-safe wrapper. `Get(ctx) (Forecast, error)` returns the cached value if fresh, refetches if stale. Single-flight on refetch (channel-broadcast pattern; 50-goroutine cold-start test asserts exactly one upstream call).
- [ ] Env-driven TTL: `WEATHER_TTL` (default `10m`). *(env wiring happens in M3.6; the Cache constructor takes a `ttl time.Duration`.)*
- [x] Test: assert a second `Get` within TTL doesn't hit upstream. Also: TTL expiry refetches, errors aren't cached, single-flight coalesces concurrent cold-starts, ctx cancellation while waiting on inflight, `ttl=0` disables caching.

### M3.3 — Add CA certs to the Docker image ✅

- [x] Builder installs `ca-certificates`; final scratch image gets `COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt`. Documented in D9 (already mentioned the eventual COPY; no new D needed).
- [x] Verified locally: built the image, ran a static Go probe inside it against `https://api.open-meteo.com/v1/forecast` → `200 OK` + real JSON. No x509 errors.

### M3.6 — Wire it all up in `main.go` ✅ (done before M3.4/M3.5 — see note below)

- [x] Read `WEATHER_LAT`, `WEATHER_LON`, `WEATHER_TTL` from env (defaults: Brighton, 10m).
- [x] Construct the cached client at boot. Inject into the handler.
- [x] On `GET /dashboard.png`, ask the cached client for a forecast (8s per-request timeout; cron-side curl timeout is 20s).
- [x] Handler renders "(weather unavailable)" if `cache.Get` errors. Last-good fallback deferred.

### M3.7 — Deploy + verify on device ✅

- [x] Push to main → GHCR publishes new `:latest`.
- [x] Operator pulled and restarted the container (running with Brighton defaults; env-var plumbing is an operator TODO in `docs/server.md`).
- [x] `/dashboard.png` from the deployed server shows real weather.
- [x] Confirmed on the Kindle panel.

### M3.5 — Compose the weather panel (after first deploy) ✅

Reordered: wired into `main.go` first with the M2-style basicfont layout so we can see weather on the wall sooner. M3.5 then refactored the layout, M3.4 swaps fonts.

- [x] `server/internal/render/panels/weather.go` with `Weather(dst, area, forecast)`. `dashboard.go` now only owns header/footer/panel placement.
- [x] Layout: current temp, condition word (WMO code → label), today H/L, observation time, fetch time, and a Bresenham line chart of the next 24h with min/max labels and 6-hourly tick marks along the bottom axis.

### M3.4 — Real fonts (embed a TTF) (after M3.5) ✅

- [x] Atkinson Hyperlegible (OFL) committed to `server/internal/render/fonts/` alongside `OFL.txt`.
- [x] `golang.org/x/image/font/opentype` pulled in via existing `golang.org/x/image` dep. New decision: [D13](decisions.md).
- [x] `//go:embed` + `fonts.Face(sizePx float64) font.Face` with per-size caching.
- [x] Migrated `panels/weather.go` and `dashboard.go` to the new font; basicfont references deleted.

---

## M4 — Polish + reliability

Big-picture goals: dashboard stays visible 24/7 with sensible battery life, refreshes survive Wi-Fi blips, and the device is mounted somewhere sensible.

### M4.1 — Sleep + scheduled wake (recon ✅, daemon impl pending)

**Architecture chosen and validated end-to-end on 2026-05-25.** See [D14](decisions.md) and the full investigation in [recon 2026-05-25-wake-investigation](recon/2026-05-25-wake-investigation.md). Implementation lands as a follow-up sub-task below.

Recon outcomes:

- [x] Investigated `linkss` screensaver pipeline. Works as a "stay visible while sleeping" mechanism but cron is suspended along with the kernel — refreshes only happen when someone taps the device. Insufficient on its own. See [recon 2026-05-25-linkss](recon/2026-05-25-linkss.md).
- [x] Tested `preventScreenSaver`-driven always-on. Works empirically, but burns Wi-Fi+CPU baseline 24/7. Rejected: the days-on-battery payoff of an eink panel is the reason we picked this device.
- [x] Validated sleep+wake architecture: `/sys/class/rtc/rtc1/wakealarm` + `echo mem > /sys/power/state` works cleanly. LIPC `rtcWakeup`/`wakeUp` are *declared* but unimplemented on this firmware. Three-cycle integrated test (suspend → wake → Wi-Fi nudge → curl) succeeded 3/3 with ~7s post-wake reassociation.
- [x] Identified prerequisites: `stop framework` + `stop lab126_gui` (eliminates `cvm` JIT crashes that otherwise abort suspends), and a `wirelessEnable 0/1` LIPC nudge after each wake (without the framework, Wi-Fi doesn't reassociate on its own).
- [x] Confirmed `scaling_governor=powersave` (396 MHz) sticks across resume.

### M4.2 — Implement the sleep+wake daemon ✅

Deployed and validated on 2026-05-26. The daemon ran ~10 hours unattended overnight at INTERVAL=300, ~125 successful cycles, no fast-return cascades, no fetch failures after the first post-wake reassociation completed.

- [x] New [`client/loop.sh`](../client/loop.sh) running the prelude + loop documented in [D14](decisions.md) / [recon 2026-05-25-wake-investigation](recon/2026-05-25-wake-investigation.md).
- [x] PID file at `$ROOT/state/loop.pid`. Single-instance guard is pidfile + `/proc` cmdline scan (the scan catches orphan daemons whose pidfile got removed while they were blocked in `echo mem`, which masks signals).
- [x] Replaced per-minute `* * * * *` crontab entry with `@reboot /mnt/us/dashboard/loop.sh`.
- [x] Watchdog: `*/5 * * * * /mnt/us/dashboard/watchdog.sh` — relaunches the daemon if its PID is stale.
- [x] Default `INTERVAL=300` (5 min) for the first soak, exposed via `config.env`.
- [x] Fast-return guard: if a cycle's `echo mem` returns in `< INTERVAL/2`, sleep the remainder before next iter.
- [x] Maintenance mode: `touch state/maintenance` to make the daemon skip suspend and poll every 30s instead, so an operator can ssh in to edit configs without racing the sleeper.
- [x] Overnight soak: 10+ hours at 5-min interval, ~125 successful cycles. Battery sampling into `state/batt.csv` working.

### M4.3 — Interval policy: production cadence + time-of-day awareness

- [x] Bumped `INTERVAL` from soak value (5 min) to 10 min (600s) on 2026-05-26. Daemon (pid 7653) running with the new cadence; first cycle confirmed `cycle … < 600s/2 — sleeping …` in the log.
- [ ] Decide whether to push the daytime cadence past 10 min. Needs a clean
      battery-only window to measure slope: `batt.csv` (2838 samples as of
      2026-06-14) spans min 4% / max 100% / avg 64%, but only ~7% of samples are
      charging, so drain segments are interleaved with charge events — isolate a
      no-charge stretch before deciding. The 4% low says power delivery (M4.6)
      matters more than shaving the cadence right now.
- [x] Schedule-aware interval (2026-06-13): `loop.sh` now picks its interval per-cycle from the wall clock — `INTERVAL` (10 min) by day, `NIGHT_INTERVAL` (1 h) from 00:00–07:00. Config-driven via `NIGHT_INTERVAL`/`NIGHT_START`/`NIGHT_END`; defaults bake in the policy. See [D15](decisions.md#d15--time-of-day-refresh-cadence) and [client.md](client.md#refresh-cadence-and-how-to-tweak-it).
- [x] **Deployed + verified on device (2026-06-14):** the device's `loop.sh` matches the repo byte-for-byte, and the night cadence is firing (1 h wakealarms observed in `loop.log` during the 00:00–07:00 window). The earlier "not yet deployed" note was stale.

### Open observation window (started 2026-05-26 ~11:11 BST)

Daemon left running unattended at `INTERVAL=600`. When picking this back up, look for:

- **`state/batt.csv` slope** — informs M4.6 (drain rate at the 10-min cadence) and feeds the M4.3 "should we go to 15 min?" decision.
- **`fetch FAILED` clusters in `state/loop.log`** — Wi-Fi flakiness patterns. Isolated failures are fine (the next cycle picks up), repeated clusters at the same time-of-day might hint at router behaviour.
- **Orphan-loop or guard-exit log lines** — `another loop.sh is already running` should NOT appear under steady-state operation. If it does, the watchdog and the daemon are racing for some reason.
- **Ghost-refresh cycles** — every 12 cycles now = every 2h at the new cadence. Should see one of these per ~2h in the log.

### M4.4 — Healthcheck wiring (server-side) ✅

The image is `FROM scratch` — no shell, no `wget`/`curl` — so a Docker
`HEALTHCHECK` can't use `CMD-SHELL`. **Solution:** the binary checks itself.

- [x] `server healthcheck` subcommand in `main.go` — GETs `127.0.0.1:$PORT/healthz` with a 2s timeout and exits 0 (200) / 1 (anything else). Unit-tested (`main_test.go`: 200, non-200, refused, bad URL).
- [x] Dockerfile `HEALTHCHECK CMD ["/server", "healthcheck"]` (30s interval, 3s timeout, 5s start-period, 3 retries). Verified against a built image — container reports `healthy`. `server.md` deploy recipes updated to drop the broken `wget` check.

### M4.5 — Daemon survival across reboots ✅

Tested on 2026-05-26 via `ssh kindle /sbin/reboot`. The daemon **does** survive a reboot, but not via the path we expected:

- **`@reboot /mnt/us/dashboard/loop.sh` is silently ignored** by busybox crond on this firmware. crond comes up at boot (verified — PID 853), reads `/etc/crontab/root`, but never executes the `@reboot` entry. No new "loop.sh starting" log line; no `loop.sh` process in `/proc`.
- **The watchdog cron fills the gap.** At the next `*/5` tick, `watchdog.sh` sees the stale pidfile (old pre-reboot pid), spawns a fresh daemon. First refresh lands within `INTERVAL` of that — median ~2.5 min after boot, worst case ~5 min. Acceptable for a wall dashboard.
- **Decision:** kept the `@reboot` line in the crontab as belt-and-braces in case a future firmware honours it; documented the actual recovery path in [client.md](client.md#rebooting-from-the-terminal). Did not invest in switching to a proper init.d / upstart job — reboots are rare and 5 min worst-case outage is fine.

### M4.6 — Battery / mount

- [ ] Sample `lipc-get-prop com.lab126.powerd battLevel` once per loop iteration into a CSV; plot drain rate over 24h.
- [ ] Decide on wall-mount hardware + power delivery (USB cable run, dock, magsafe-style?).
- [ ] Long-soak test (24h) and capture battery drain at the production interval.

---

## M5 — Composable widgets ✅

Full design + rationale in [widgets.md](widgets.md); separation/safety decision in [D16](decisions.md#d16--widget-data-layer-in-repo-providers-secrets-via-env). Move from one hard-coded layout to small widgets on a **2×2 grid + spans** (portrait default, landscape supported), with a typed **data layer** behind per-domain provider interfaces. Integration code stays in this public repo; secrets + personal config live only in the deployment env. Native iOS/macOS widgets are a **non-goal**. Single static layout for now.

Reshaped on 2026-06-14 (see [D17](decisions.md#d17--m5-widget-build-redesign-over-byte-for-byte-port-three-weather-cards-on-a-filling-22)): the
build is a **redesign**, not a byte-for-byte port — three weather cards on a
filling 2×2 grid, developed against demo data first.

- [x] ~~**M5.0** — Widget seam refactor, no behaviour change (golden test).~~
      **Dropped** — replaced by a deliberate redesign (D17). Tests assert
      structure (grid tiling, widget ink, model shape) rather than PNG parity.
- [x] **M5.1** — 2×2 grid + orientation. `internal/render/grid.go`
      (footprint→rect, filling cells, fixed header/footer bands);
      `?orientation=landscape`, portrait default. Rect math unit-tested.
- [x] **M5.2** — Data layer + `DemoWeather`. `internal/data` defines
      `WeatherModel`/`WeatherProvider` (incl. precip fields) + `DemoWeather`;
      widgets render with zero network. Demo is the default provider during M5.
- [x] **M5.3** — Real weather provider behind the seam. The Open-Meteo client now
      fetches `precipitation_probability` + `precipitation` (hourly) and a 3-day
      daily block (max/min/weather code/peak precip probability); `data.OpenMeteo`
      maps the full `Hourly` + 3 `Days` onto `WeatherModel`, and `openmeteo` is
      the default provider (`demo` still available). OpenWeatherMap (env key path)
      still optional.
- [x] **M5.4** — Composition exercised with three widgets: `WeatherToday` (1×1),
      `WeatherForecast` (1×1), `Rain` (2×1, rect-agnostic — also rendable in the
      footer via `?rain=footer`). A distinct non-weather widget (clock/date) is
      still open if we want one.
- [x] **M5.6** — Layout decisions moved server-side so the device fetches a bare
      `/dashboard.png`: rain defaults to the footer strip (`?rain=card` opts into
      the in-grid card) and orientation is a server setting
      (`DASHBOARD_ORIENTATION`, `?orientation=` overrides per request). The
      preview page only drives device telemetry (`batt`/`plug`).

**Definition of done met:** three composable weather widgets render on the 2×2
grid from a typed data layer, fed by the live Open-Meteo provider (default), and
deployed on the wall panel. Layout choices live on the server; the Kindle's
request carries only its own telemetry.

Carried forward (not part of M5's shipped scope):
- **First private source** → promoted to its own milestone: **M6 — Calendar**
  (Calendar chosen over Home Assistant, 2026-06-14). See the M6 section below.
- A distinct non-weather widget (clock/date) on the grid, if wanted.

---

## M6 — First private source: Calendar

The first integration that needs **secrets + personal identifiers**, behind the
existing `data` provider seam (decision [D16](decisions.md#d16--widget-data-layer-in-repo-providers-secrets-via-env)).
Goal: an agenda widget showing the next few events, filling the empty
bottom-left grid cell (the one freed when rain renders in the footer). Decided
2026-06-14: **Calendar first** (over Home Assistant).

Sequenced so each step ends runnable and the secret path is provably inert
without config:

- [x] **M6.0 — `gitleaks` CI guard (prerequisite).** ✅ `secrets` job in
      `ci.yml` runs `gitleaks/gitleaks-action@v2` (full history on push, diff on
      PR); local pre-commit/pre-push hint documented in
      [server.md → Secret hygiene](server.md#secret-hygiene--config-public-repo).
      Tool choice recorded in [D18](decisions.md#d18--secret-scan-ci-guard-gitleaks).
      Verified clean locally (`gitleaks git`, 48 commits, no leaks).
- [x] **M6.1 — Auth approach + data model.** ✅ Chose the Google Calendar
      **secret iCal URL** (`CALENDAR_ICS_URL`, read-only, no OAuth) — see
      [D19](decisions.md#d19--calendar-auth-google-calendar-secret-ical-url).
      `data.CalendarModel` (events: title/start/end/all-day) + `Upcoming(from,n)`
      helper, `CalendarProvider` interface, and `DemoCalendar` fixture landed in
      `internal/data/` with tests.
- [x] **M6.2 — ICS fetch + parse.** ✅ Chose **stdlib + bounded-horizon RRULE**
      over an ical dep — see [D20](decisions.md#d20--ics-parsing-stdlib-bounded-horizon-recurrence-no-ical-dependency).
      New `internal/calendar/` package: `Client` (fetch), hand-rolled VEVENT
      parser (line unfolding, TZID/UTC/floating/all-day, `time/tzdata` embedded
      for the scratch image), RRULE subset (DAILY/WEEKLY/MONTHLY/YEARLY +
      INTERVAL/COUNT/UNTIL/BYDAY/BYMONTHDAY) with EXDATE + RECURRENCE-ID
      overrides, single-flight TTL `Cache` mirroring weather, and an `Expand`
      windower. `data.ICSCalendar` adapts it onto the provider seam. Thoroughly
      unit-tested (parse, recurrence incl. DST/short-month, override
      suppression, cache, adapter); golangci-lint clean, no new module.
- [x] **M6.3 — `CalendarAgenda` widget.** ✅ 1×1 card listing the next N events
      (default 3), each a title + relative when-label ("Today · 14:30",
      "Tomorrow · all day", "Mon · 09:00", "22 Jun · …"), with two-line title
      wrapping (M6.5), an empty "Nothing scheduled" state, and dynamic row height
      that fits the cell (mirrors the forecast card's label/rule/row idiom +
      `vscale`).
      Developed and eyeballed against `DemoCalendar`; unit-tested
      (day/when labels, truncation, footprint, ink, empty state).
- [x] **M6.4 — Wire + place.** ✅ `buildCalendarProvider` in `main.go` selects
      the source: `CALENDAR_ICS_URL` (live, cached for `CALENDAR_TTL`, default
      15m), `CALENDAR_PROVIDER=demo` (fixture), or **nil/inert when unset**
      (clone-safe — no agenda). The handler fetches it independently of weather
      (a calendar failure just omits the card). `render.Options.Calendar` places
      `CalendarAgenda` in the bottom-left cell when rain is in the footer.
      `server.md` documents `CALENDAR_ICS_URL`/`CALENDAR_PROVIDER`/`CALENDAR_TTL`
      with a **placeholder** URL + secret-hygiene note. The URL is logged only as
      a TTL, never echoed. **Deployed + verified on the panel (2026-06-14):** the
      operator set the secret in the deployment env, redeployed the new image, and
      confirmed the agenda renders from the live feed.
- [x] **M6.5 — Two-line titles.** ✅ Long titles were truncated hard in the 1×1
      cell (only ~244px wide at the 30px legibility floor). Rather than shrink
      the font or widen the card, titles now wrap to **at most two lines** and
      collapse back to one when they fit (`wrapToWidth`); the last line is
      ellipsised only on genuine overflow. The card flows variable-height blocks
      top-down and drops a trailing event rather than clipping it mid-row, so
      2–3 events show comfortably. Default cap lowered 4 → 3. The empty
      bottom-right cell stays free for a future widget (e.g. a rolling month).
      Titles are also sanitised: runes the Atkinson font can't render (emoji,
      pictographs) are stripped via `fonts.HasGlyph` so they don't draw as blank
      "tofu" boxes, with the leftover whitespace collapsed — accented Latin
      (å/ä/ö etc.) is kept, since coverage is checked against the actual font.

> **Secret hygiene reminder:** the calendar URL/token + any calendar IDs are
> secret/personal — env only, never committed, never in the image (it stays
> `FROM scratch`). The real deployment value lives in the homelab config, not
> the repo.

---

## M7 — Rolling month tile

Goal: fill the last empty grid cell (bottom-right) and give the calendar a
spatial companion to the agenda's chronological list. Reuses the existing
`CalendarModel` — no new provider, secret, or `gitleaks` surface; pure render
layer.

- [x] **M7.0 — `CalendarMonth` widget.** ✅ 1×1 rolling grid in the bottom-right
      cell: Monday-first, starting on the current week, `Weeks` rows (default 4 =
      28 days). Today is highlighted with a filled chip + white number; past days
      are dimmed; days with an event get a dot (start-day, in `now`'s location).
      Header is the month name, or a spanning `Jan – Feb` form when the weeks
      straddle a boundary.
- [x] **M7.1 — "Later" footer complements the agenda.** ✅ Below the grid, a
      short list shows the next events *beyond* the agenda's window. Both tiles
      read the same model; the agenda shows `Upcoming(now, defaultAgendaEvents)`
      and the month footer shows the next ~2 after that (shared
      `defaultAgendaEvents` constant), so they complement rather than duplicate.
      Titles reuse the agenda's `sanitizeTitle`/`truncateToWidth`.
- [x] **M7.2 — Wire + place.** ✅ Rendered alongside the agenda under the same
      condition (Calendar set + rain in footer). Unit-tested (later-tail
      selection, empty tail, event-day set, ink/empty render).
- [x] **M7.3 — Layout swap + polish.** ✅ Rearranged the grid: **calendar on the
      top row** (month grid top-left `CellRect(0,0)`, agenda top-right
      `CellRect(1,0)`), **weather on the bottom row** (today bottom-left,
      forecast bottom-right) — the calendar leads since "what's coming up" is the
      glanceable thing. `drawAgenda` → `drawCalendar`; weather always occupies
      the bottom row, and when `RainInFooter` is false the rain card now takes
      the *top* row (calendar yields, weather stays visible). Plus: a light
      vertical rule before the Saturday column sets the weekend apart (`vLine`
      helper), and the header shows the current temperature after the date
      (`drawHeader` now takes the weather model). **Deployed + verified on the
      panel (2026-06-14).**
- [x] **M7.4 — "Updated" time in the header.** ✅ The last-refresh time
      (`updated 16:23`) now renders light/small trailing the date+temp in the
      header, so it's always visible (it previously lived in the footer credit,
      which is hidden whenever rain is in the footer — i.e. the default). Removed
      the now-redundant copy from `drawFooterCredit` (footer keeps just the
      project credit). **Deployed + verified on the panel (2026-06-14).**

---

## M8 — Energy card

Goal: show what the home used on the latest finished day, and whether that was
more or less than usual ([issue #1](https://github.com/daltonbr/kindle-dashboard/issues/1)).

- [x] **M8.0: model, demo data and card.** `Energy` (1×1) shows the total cost,
      then one block per fuel: cost, kWh, last 7 days and a comparison with a
      usual day. It replaces `WeatherToday` when an energy model is present; the
      header and forecast already cover what that card showed.
- [x] **M8.1: Home Assistant provider.** Sensors for totals, long-term statistics
      for history, off without config. See [D23](decisions.md#d23--energy-source-home-assistant-sensors-for-totals-websocket-for-history).
- [x] **M8.2: deploy (2026-12-31).** Runs with a non-admin Home Assistant user's
      token, which is enough to read the history. The card moved on to the next
      day by itself, and recovered after a restart of its host.

Later: water once its readings are available, and a long-term tile (below).

---

## Post-M4 ideas (not committed)

Pull from this list when M4 is done — don't start in parallel.

- Calendar panel (CalDAV / Google Calendar via a local sync helper)
- Kanban / chore tracker panel
- Long-term energy tile: weekly or monthly totals, taking turns with another tile. The Home Assistant statistics already hold the data. See [issue #2](https://github.com/daltonbr/kindle-dashboard/issues/2)
- "Now playing" panel
- Multiple dashboard layouts selected via query param (`?layout=morning`, etc.)
- Configuration API the Kindle polls for refresh hints
- **Flexible refresh agenda** — generalize the two-regime day/night cadence (D15) into an arbitrary schedule: per-hour intervals, multiple windows, or a weekday/weekend split. Deferred 2026-06-13 in favour of shipping the simple two-regime version first and letting `batt.csv` show whether the extra flexibility earns its complexity.
- Support for additional eink devices at other resolutions
- Migrate `client/refresh.sh` install to a small `client/install.sh` once we have >1 client artifact
