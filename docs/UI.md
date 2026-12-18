# Embedded Watch UI

The browser UI is plain HTML/CSS/JavaScript, embedded in the Go binary from
`cmd/server/web/`. No bundler, npm install, external assets or new dependency is
needed. `web.go` composes the shell's template markers at startup. `/` serves the
shell and `/web/` serves assets with MIME types and revalidation (`no-cache`).

- `index.html`: frame, Watch roots/templates, tabs and Settings.
- `shared.css` / `shared.js`: common styles, existing preference keys, registry,
  one canonical status websocket with REST fallback, one display websocket with
  snapshot fallback, and existing settings/action wiring.
- `layouts/<name>.html`, `.css`, `.js`: each layout's template, scoped styles and
  renderers. Front Panel and Operator retain their original markup and behavior.
- `dashboard.js` / `dashboard.css`: display-only normalization, model config,
  one animation clock, stale-contact presentation and day/night palette.

A new layout needs an embedded fragment in `loadWebPage`, a shell root/marker,
its stylesheet/script links and a `WATCH_LAYOUTS` registration. Initialization
runs after templates are mounted and the shared status subscriber set exists.
Use `subscribeStatus` rather than opening another websocket or polling clock.
Classic's SVG gradients have distinct IDs for each meter.

## Display-only semantics

Classic, Glance and Strip never send an amp action or change server settings.
They use canonical `/api/v1/status` fields, not guessed LCD text. Nil/non-finite
meters remain `--`; zero is a valid reading. RX does not fabricate a zero-power
or unity-SWR sample. Missing TX state is explicitly `TX --`. Last readings are
dimmed when the authoritative server reports no recent amp contact, or no
status has arrived for five seconds on the browser's monotonic clock (including
a frozen-open websocket). Server/browser wall-clock skew is never used to
judge contact. The shared fallback timer probes REST when a display-only layout
has had no status event for two seconds: an open changed-only websocket may
legitimately be silent while the amp status stays constant. Warnings/alarms stay readable.

`Dashboard.models` is keyed by canonical `modelName`, with a default for unknown
models. Ranges and green/orange/red boundaries come from the five
ui_gauge nodes in docs/integrations/node-red-example-flow.json:

| Meter | Range | Orange starts | Red starts |
| --- | --- | --- | --- |
| Power, 1.3K-FA | 0–1300 W | 520 W | 1040 W |
| Power, 1.5K-FA / unknown | 0–1500 W | 600 W | 1200 W |
| Power, 2K-FA | 0–2000 W | 800 W | 1600 W |
| SWR, all models | 1–3 | 1.5 | 2 |
| PA amps, all models | 0–60 A | 20 A | 35 A |
| PA volts, all models | 0–60 V | 44 V | 52 V |
| Temperature, all models | 0–120 °C | 60 °C | 85 °C |

Power bands scale at 40%/80% for each model. Classic shows colored scale arcs;
Glance/Strip color their power bars and numeric SWR/current/voltage/temperature
readouts. Temperature is numeric, not a dial, in these three skins. Operator
uses the same profile for its bar full scales. The protocol tests report 48.6 V
(internal/protocol/status_test.go), and runtime specimens use 47.5–48.5 V;
captured standby fixtures report 0 V. None establishes a normal voltage above
52 V, so the Node-RED voltage range/bands are retained without inventing a
model-specific exception. These are display conventions, not calibrated
hardware operating limits. These colors/red zones have no connection to
server protection settings. Temperature displays are Celsius. URL overrides
(`layout`, `kiosk`, `night`) are page-local; only the explicit Settings save writes
browser-local display preferences. Kiosk hides page chrome, not browser chrome
by force, and does not make Front Panel/Operator read-only.

## Verification

```sh
go build ./...
go test ./...
node --test tests/dashboard.test.mjs
# Start with a fresh config with no serialPort to use built-in fixture data.
go run ./cmd/server -addr 127.0.0.1:18090 -config /tmp/amp-ui-fixture.json
# In another terminal (Chrome path can be overridden with CHROME):
AMP_UI_URL=http://127.0.0.1:18090 AMP_UI_SCREENSHOTS=/tmp/amp-ui-shots \
  node tests/dashboard-browser.mjs
```

The Go tests cover embedded asset delivery/MIME/cache and mounted display-only
templates/manifest/icons. Node checks exercise optional canonical fields,
thresholds and peak-hold semantics. The actual Chrome/HTTP harness verifies all
five kiosk layouts, non-persisting URL overrides, local Settings, socket count,
unknown/zero/TX/RX states, warnings/alarms, disconnect dimming, SVG ID uniqueness,
compact Strip width and absence of HTTP writes/browser exceptions. Controlled
status specimens in this harness are test data, never shipped UI telemetry.
The normal fixture screenshots exercise the real server's sparse fallback.
Installation/fullscreen availability still needs testing on the target tablet;
there is deliberately no service worker/offline cache.
