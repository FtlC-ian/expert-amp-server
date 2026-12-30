# Expert Amp Server

Expert Amp Server lets you monitor and control an SPE Expert amplifier from a web browser. Connect a Windows PC, Raspberry Pi or Linux computer to the amp by USB, then open the dashboard on that computer or another device on your station network. You can see the amp's display and use its front-panel controls without the vendor Windows app. A signed command-line build for Apple silicon Macs is also provided.

![Front Panel layout](docs/reference/screens/watch-panel/front-panel-default.png)

**Trusted station network only.** There is no login. Anyone who can reach the server can control the amplifier. Do not expose it to the public internet. See [Network and safety model](#network-and-safety-model) before allowing access from other devices.

## Get started

Download, install, and open the dashboard. You do not need Go or the source code to use a release.

### Windows

1. Download the Windows x64 installer, `expert-amp-server_v0.5.4_windows_setup.exe`, from [GitHub Releases](https://github.com/FtlC-ian/expert-amp-server/releases/latest).
2. Run the installer and approve the administrator prompt. The installer is not signed yet, so Windows may warn you. See the [Windows installation guide](docs/INSTALL_WINDOWS.md) for what to click. The box "Allow other devices on my home network" is ticked by default. Untick it if you only use the amp from this PC, because the dashboard has no password.
3. Connect the amp's USB control port, then open **Expert Amp Server Dashboard** from the Start menu. In **Settings**, select the amp's COM port, save, and press **Restart Server**.

The server runs in the background. You can also open <http://localhost:8088/> on the Windows PC.

If you prefer to run it manually without installing a Windows service, the same release includes `expert-amp-server_v0.5.4_windows_amd64.exe`. Run it from a folder you want to keep, leave its window open, and visit <http://localhost:8088/>.

### Raspberry Pi / Linux

1. Download the binary for your computer from [GitHub Releases](https://github.com/FtlC-ian/expert-amp-server/releases/latest): Linux ARM64 for a 64-bit Pi, ARMv7 for a 32-bit Pi, or AMD64 for an x64 Linux PC. If you are not sure which, choose ARM64 for a Pi 4 or 5 running 64-bit Raspberry Pi OS.
2. Follow the [Raspberry Pi / Linux guide](docs/INSTALL_PI.md). It shows how to start the program, let it use the USB port, and keep it running in the background.
3. Connect the amp's USB control port and open `http://YOUR-COMPUTER-IP:8088/` on your trusted station network. In **Settings**, choose the serial port, save, and press **Restart Server**.

### macOS

The release also includes a `darwin/arm64` command-line binary for Apple silicon Macs, not a `.pkg` installer or a Mac app. It is signed and notarized by Apple, and it has been tested with a 1.3K-FA over USB. There is no Intel Mac binary.

1. Download `expert-amp-server_v0.5.4_darwin_arm64` from [GitHub Releases](https://github.com/FtlC-ian/expert-amp-server/releases/latest). Put it in a folder you want to keep.
2. In Terminal, change to that folder and run:

   ```sh
   chmod +x expert-amp-server_v0.5.4_darwin_arm64
   ./expert-amp-server_v0.5.4_darwin_arm64 -config ./config.json
   ```

3. Keep Terminal open. Connect the amp's USB control port and open <http://localhost:8088/>. The serial port name looks like `/dev/cu.usbserial-...` or `/dev/cu.usbmodem...`. In **Settings**, choose the amp's serial port, save, then stop the server with Control-C and run the same command again.

From v0.5.3 on, the Mac binary is signed and notarized, so macOS opens it normally. Releases before v0.5.3 are not. If macOS refuses to open one of those, run `xattr -d com.apple.quarantine` followed by the file name in Terminal, then try again.

This is a manual setup, not an installer-managed background service.

### Code signing

Release builds are made by GitHub Actions from this public repository, with `SHA256SUMS` and GitHub build attestations you can check. Starting with v0.5.3, the macOS binary is signed with the maintainer's Apple Developer ID and notarized by Apple. Windows files are not signed yet. The project applied to the SignPath Foundation for free code signing in December 2026. They declined for now because the project does not have enough public adoption yet, and invited us to apply again later. Until then, Windows may warn that the installer is from an unrecognized publisher. See the [code signing policy](docs/CODE_SIGNING.md) for details and how to verify a download.

## What you need

- An SPE Expert amplifier.
- A Windows PC, Raspberry Pi, Linux computer, or Apple silicon Mac near the amp. Use a machine supported by the release downloads listed above.
- A USB cable from that computer to the amp's built-in USB Type-B control port. Do not use the separate CAT radio serial ports for Expert Amp Server.
- A trusted station LAN if you want to open the dashboard from another computer or phone.

Development and fan-control hardware testing use a First Series Expert 1.3K-FA. Users have also reported the server working on Expert 1.5K-FA and 2K-FA amplifiers; one 2K-FA installation uses the confirmed 57600 troubleshooting fallback.

The Windows installer was tested on Windows 11, and the macOS build on an Apple silicon Mac, each with a 1.3K-FA over USB.

Fan-control profiles are hardware-confirmed for the First Series 1.3K-FA, Second Series 1.5K-FA, and exact-firmware Third Series 2K-FA. See [Fan cooling and temperature safety](#fan-cooling-and-temperature-safety) for the limits before enabling automation.

## What it does

- Mirrors the SPE LCD display in a browser.
- Provides Front Panel and compact Operator layouts for day-to-day amp monitoring and control.
- Gives you local-network amp controls: operate/standby, power level, antenna, input, tune, display/menu controls, and power-off where supported.
- Adds display-verified manual and automatic fan cooling with timed Fan Boost, plus optional state-gated overtemperature standby protection.
- Includes a disabled-by-default Menu Debug & Reporting wizard for automatic evidence-gated fan compatibility tests and sanitized reports; bank topology remains available to explicit API clients.
- For developers: provides a documented HTTP/WebSocket API, a way for other programs to read amp readings and send controls, with live updates. It can support custom station dashboards and future gauges in Thetis, the radio-control software.
- Includes an example dashboard for Node-RED, a tool that lets you connect devices and automate tasks by joining blocks on screen.
- Includes Windows installation and Raspberry Pi/Linux service setup instructions, plus a release build helper.
- Shows a dismissible notice when a newer stable version is available. Your browser checks GitHub at most once a day; nothing is installed automatically. To stop checks, clear **Check GitHub for new versions (once a day)** in **Settings → Advanced Serial** and save. The check shares your browser's IP address with GitHub. See the [privacy policy](docs/PRIVACY.md).

More guides:

- [Windows x64 installation](docs/INSTALL_WINDOWS.md)
- [Watch layouts and kiosk displays](docs/UI.md)

## Reference

The sections below cover the other layouts, network safety, development, the API, and optional integrations. You do not need them to install and open the dashboard.

### Screenshots

#### Front Panel

The Front Panel layout is shown at the top of this page.

#### Operator

![Operator layout](docs/reference/screens/watch-operator/operator-default.png)

#### Compact Operator

![Compact Operator layout with LCD hidden](docs/reference/screens/watch-operator/operator-narrow-lcd-hidden.png)

#### Node-RED dashboard example

![Node-RED dashboard example](docs/reference/screens/node-red/node-red-dashboard-650-display-open-operate.png)

### Network and safety model

Expert Amp Server is a trusted-LAN station appliance. The default listen address `:8088` intentionally accepts connections from other machines on the local network because the normal setup is a radio-side Pi serving a browser, logger, Node-RED instance, or radio-control PC elsewhere on the same LAN.

Do not expose it directly to the public internet. The HTTP API includes state-changing routes for amp controls, settings, wake, and restart, and it does not currently implement authentication. The raw TCP listener also has no authentication or encryption, and WebSocket origins are not restricted. A LAN, VPN, or reverse proxy does not itself add application authorization: restrict access to trusted operators with your own network/access controls.

This software controls RF hardware. It is believed to match the documented and observed transport behavior, but you are responsible for deciding whether it is appropriate for your station and amplifier.

### Quick start for local development

One practical radio-side setup is an Apache Labs ANAN G2 / G2 Ultra with its internal Raspberry Pi Compute Module connected directly to the amp over USB. If you use Saturn/p2app remotely, see also the related p2app SPE CAT work for feeding band/frequency/TX state to the amp from the radio side.

```bash
git clone https://github.com/FtlC-ian/expert-amp-server.git
cd expert-amp-server
go run ./cmd/server -addr :8088 -poll-interval 125ms
```

Open <http://localhost:8088/>.

If no serial port is configured, the app starts in setup/fixture mode and the Settings tab lets you enter a persistent config. For real installs, prefer an explicit config path; see the Raspberry Pi install guide.

`serialAssertDTR` and `serialAssertRTS` default to `false` when absent. Explicit saved `true` or `false` values are preserved. Holding these lines asserted can power some amps (including the 1.3K-FA) straight back on after shutdown. To turn them off in an existing config, uncheck **Assert DTR during normal operation** and **Assert RTS during normal operation** in **Settings**, save, and restart the server. The dedicated **Wake** action opens its own port and pulses the lines; ingest then reopens with the configured values. Telemetry has been verified on real hardware with both off.

Windows applies the idle-low request during port setup. Linux and macOS clear the lines after opening, so a brief high pulse during open is still possible. Transports such as PTYs or network serial bridges that reject modem-bit ioctls are retried without initial modem-bit control; with both settings off, ingest does not require those ioctls.

For network serial, see the install guide's [SPE-LAN-UNIT firmware evidence and limitations](docs/INSTALL_PI.md#network-serial-and-spe-lan-unit). Direct USB is recommended where practical.

Third Series Expert 2K-FA production fan control additionally requires the operator-declared actual `fanPolicyFirmwareVersion` setting to equal `Rel.26_03_24_A` or `Rel.08_06_26_A` exactly. Status polling does not attest firmware, so empty, mistyped, case-variant, or other values advertise no supported modes and remain blocked before any amplifier command.

#### Raw serial-over-TCP passthrough (optional, off by default)

`rawPassthroughEnabled` exposes the amplifier's serial link on
`rawPassthroughListenAddress` (default `:7388`, matching the SPE-LAN-UNIT's own
virtual COM port) so a single external client, such as SPE Expert Controller
over TCP/IP, can drive the amplifier through the machine already running this
server, with no second cable.

**It requires a configured `serialPort` and a `pollingMode` other than `off`.**
Passthrough leases the serial source, and no serial source is created while
polling is off, so the two settings contradict each other: `POST
/api/v1/settings` refuses the combination with HTTP 400 rather than saving a
configuration that asks for passthrough and reports it unavailable. A
configuration already on disk still starts. A conflict you can fix with one
request should not stop the server and take overtemperature standby down with
it. `GET /api/v1/raw-passthrough` says in `note` which setting won.

The amplifier tolerates one serial master, so this is an exclusive lease. While
a client is connected the server stops its own polling and refuses its own
button and wake writes with HTTP 409; on disconnect it reclaims the port and
resumes automatically. A second concurrent client is rejected.

**Server-side automatic controls are unavailable during a session. By default a
session is refused while one is armed.** If automatic fan control or
overtemperature standby is armed, a connecting client is refused: the server
closes the connection without sending a byte, so the client sees a clean EOF (or
`ECONNRESET` if it wrote first) and some clients show only a retry spinner. The
reason is not delivered on the raw socket: that socket carries the amplifier's
stream and nothing else. Read it from the server log or
`GET /api/v1/raw-passthrough`, which names each control to disarm. Nothing is
silently suspended and nothing is automatically restored afterwards. Choosing
passthrough means knowingly running without those controls for as long as the
client is connected. This does not replace or establish the behavior of the amplifier's own protection firmware.

Set `rawPassthroughAllowWhileArmed: true` to admit leases without disarming.
It defaults to false and takes effect live, without restart, because admission
already reads the current settings inside the settings transaction boundary.
Saved arming settings never change for a lease, including on crash, kill or
reboot. Armed controls are reported as paused, not as functioning protection.
After disconnect the existing reclaim path waits for the first fresh direct
`status-poll` before control can act again, with all normal safety gates intact.
Turning the option off does not terminate an active lease; it gates the next one.
With this option on, while a client holds the lease the only overtemperature
protection is the amplifier's own firmware stepdown. An unattended lease can run
indefinitely. Raw TCP is unauthenticated and unencrypted. Restrict it to trusted
operators and never rely on tapped telemetry for server protection.

The dashboard and API keep working meanwhile: the server passively decodes the
amplifier→client direction as it forwards it, so while the external client polls
status, telemetry keeps updating. That state is labelled
`provenance: "passthrough-tap"`, is shown for display only, goes stale normally
when the client stops polling, and is never accepted as authority to actuate the
amplifier. The server injects no bytes of its own while the lease is held.

A client that never polls `0x90` is normal. Expert Controller Plus reads the
display and nothing else, in receive and under transmit alike. In that case
there is no tapped status to show, so canonical status reports display-derived
state alone for the session: the pre-lease status-poll reading is dropped as the
lease begins rather than served as though something were still refreshing it.

What that looks like in practice depends on the field. Values the amplifier also
prints on its LCD (temperature, output level, SWR, TX) keep being reported,
because the display tap is still decoding them, but they arrive as
`provenance: "display-frame"` with display-derived confidence rather than as a
status poll. Values only the status reply carries, such as the protocol band
code and text, drop out until polling resumes. `recentContact` follows accepted
display arrivals, including identical frames, and expires after five seconds
without contact. Runtime `displayReceivedAt` is the arrival clock; `sequence`
and `updatedAt` remain content-change clocks. A static screen can stay in contact
without publishing display-change events. Neither contact nor provenance alone
authorizes an amplifier write; controls require their own fresh native-status,
model/session, and action-specific evidence.

A client that does ask for `0x90` gets its reply reported as
`provenance: "passthrough-tap"`, but only while it keeps asking. Nothing obliges
it to, so a tap that stops being refreshed expires back to display-derived state
rather than outranking newer display telemetry indefinitely. This is the same place a
lease that never tapped anything starts from.

Check `GET /api/v1/raw-passthrough`: it reports `blockedByArmedControls` when a
session would be refused, `tapFresh` for display freshness, and
`automaticControlsAvailable`, which reports whether the server owns the serial
port: false for the lifetime of a lease, true when no client is connected. It
does not report whether a control is armed; `armedControls` does that.
`blockedByArmedControls` is empty with the opt-in on. While leased,
`pausedForLease` names the armed controls that cannot act, even if the option is
then turned off. The same `pausedForLease` list appears in `/api/v1/status` and
its WebSocket, with updates within one second even if no telemetry changes.
The list is omitted when empty, including after disconnect.
`listenerAvailable` reports whether the TCP listener actually bound. `enabled`
means configured *and* running, so a listener that failed to bind reports
`enabled: false` alongside `listenerAvailable: false`, with the bind error in
`note`. That pair is what tells a passthrough that could not start from one you
turned off.

Arming automatic fan control or overtemperature standby is refused with HTTP 409
while a client holds the port unless `rawPassthroughAllowWhileArmed` is true in
the resulting settings. With the opt-in on, arming succeeds and those controls
are reported as paused until disconnect. Disarming is always allowed.
`rawPassthroughEnabled` and
`rawPassthroughListenAddress` take effect on restart, because the listener is
built from the startup configuration.

#### Optional raw client idle timeout

`rawPassthroughClientIdleTimeoutSeconds` defaults to `0` (disabled). Set an integer
from `3` through `86400` to close a lease after that many seconds without bytes
from the client. Three seconds permits several missed SmartSDR half-second polls;
a quiet client such as SPE Expert Controller Plus may still be disconnected, so
leave this disabled unless the client has a known polling cadence. Amplifier-only
traffic never renews it. Changes are persisted and require restart, like the
listener settings. Normal release reclaims the port and fresh direct polling
restores control authority. `GET /api/v1/raw-passthrough` reports the configured
`clientIdleTimeoutSeconds` (the running value when a controller exists) and
`lastReleaseReason`, including `client-idle-timeout`. The reason is in-memory,
retained until the next release, and resets on restart.

### API highlights

Canonical API routes live under `/api/v1/...`.

Useful starting points:

```bash
curl http://localhost:8088/healthz
curl http://localhost:8088/api/v1/version
curl http://localhost:8088/api/v1/status
curl http://localhost:8088/api/v1/runtime/snapshot
curl http://localhost:8088/api/v1/display/text | jq
curl -o screen.png http://localhost:8088/api/v1/display/render.png
```

`GET /api/v1/display/text` provides the current eight-row LCD as fixed-width decoded text, including highlighted ranges and selected text for screen-reader clients. The bundled `display-capture` command can passively record unique display states using GET requests only. See [Display accessibility and passive capture](docs/DISPLAY_ACCESSIBILITY.md) for the response contract and capture workflow.

The app also serves:

- OpenAPI JSON at `/api/v1/openapi.json`
- local API docs at `/api/v1/docs`
- status websocket at `/api/v1/status/ws`
- display invalidation websocket at `/api/v1/display/ws`

### Fan cooling and temperature safety

Manual Fan Boost, Fan Normal, Fan Auto, and Verify controls use a display-verified transaction instead of a blind button macro. The controller temporarily enters STANDBY when necessary, pauses all menu writes during TX, verifies each expected LCD screen, saves the setting, and restores OPERATE only when it owned that transition. A timed Fan Boost begins its timer only after CONTEST mode is verified.

Production fan control is hardware-confirmed on the First Series Expert 1.3K-FA, CONFIG-first Second Series Expert 1.5K-FA, and the exact firmware-bound Third Series Expert 2K-FA topology. The API advertises `supportedModes` per promoted model; these profiles report `normal` and `contest`. For Third Series, hardware QUIET maps to logical Normal and hardware NORMAL maps to logical high cooling (`contest`). That profile starts only from verified STANDBY/RX and never sends DISPLAY or an OPERATE/STANDBY command. Unsupported model or firmware combinations report no modes and stop before SET; an unexpected screen stops the transaction rather than continuing.

Each navigation receipt retains the newest 32 exact verified semantic LCD waypoints in `navigation.waypointTrace`, suppresses consecutive duplicates, and reports any one-shot DISPLAY recovery attempt and recognized origin separately. It never includes raw LCD content, and a replacement transaction starts with a fresh trace.

Unattended startup verification has one narrowly reviewed recovery capability for the First Series 1.3K-FA and Second Series 1.5K-FA: after a mismatch or timeout while actively traversing that profile's exact setup-grid waypoint, it may send DISPLAY once and retain ownership until a newer checksum-valid STANDBY/RX home frame arrives. It never runs from a submenu, stale or cross-family screen, TX or unknown RX state, another model, or a manual/API transaction. Recovery does not make verification successful; the failed transaction remains latched until explicitly cleared.

Automatic fan cooling is disabled by default. Optional overtemperature standby is separately armed, requires fresh protocol-native OPERATE and RX status, sends one documented OPERATE toggle per hot episode, and never retries, powers off, or wakes the amplifier.

Important upgrade note: the amplifier status protocol sends temperature numbers without a unit. Before enabling temperature monitoring or fan automation, set `amplifierTemperatureUnit` to match the amplifier SET menu (`C` or `F`). All thresholds and API fields ending in `C` remain canonical Celsius.

SPE documents a maximum rate of `115200` with automatic adaptation to lower speeds, so that remains the server default. One field-tested 2K-FA installation only communicated reliably at `57600`; use that as a troubleshooting fallback, not as a model-wide requirement.

#### Display-only temperature judgement

For spoken or visual watchers, `/api/v1/status` and `/api/v1/status/ws` include
`displayTemperatureWarning`. Its `state` is `normal`, `warning`, or `trip`, using
the hottest displayed sensor and the existing `temperatureWarningC` and
`temperatureTripC` settings, even when safety monitoring is disabled. The object
includes `provenance`, `temperatureC`, `sensor`, and the thresholds used. Without
thresholds it says `disabled`; without a recent reading it says `unavailable`,
with a `reason` and no current temperature. Tapped evidence retains provenance
`passthrough-tap`. This is display-only, not an amplifier alarm or protection
action, and it never latches or uses the safety reset threshold. Settings changes
apply live. Watch `pausedForLease` alongside it to announce which saved armed
controls are currently paused; an absent or empty list means none are paused.

### Menu Debug & Reporting

To disable all diagnostic uploads while keeping local previews/downloads, set
`"menuReportUploadsEnabled": false` in `config.json` (also supported by the
settings API). It defaults to `true`, which permits uploads but never replaces
per-report explicit consent. The Windows installer presents a privacy notice
and checked-by-default optional-upload task; upgrades preserve an existing
explicit setting. Silent installs apply the default, or accept
`/TASKS="!diagnosticuploads"` for a new-install opt-out. This setting overrides
the collector flag/environment variable. See the [privacy policy](docs/PRIVACY.md),
including the equivalent Linux/Raspberry Pi configuration.

When an upload choice is already saved, the installer hides its upload task and
keeps that choice. Change it in dashboard **Settings → Advanced Serial → Allow
optional diagnostic report uploads**, then save; the upload choice takes effect
immediately.

The advanced Menu Debug wizard is disabled by default and intended for supervised compatibility testing. Arming requires the exact acknowledgement, fresh protocol STANDBY/RX, a checksum-valid STANDBY home display, inactive fan control, disarmed overtemperature standby, and an exclusive actuation lease. The built-in wizard requests only the fan capability, so successful fan verification finalizes its report without silently continuing into separate bank discovery; API clients may still request bank topology explicitly. One guarded start runs discovery and the frozen apply plan automatically, but every command still receives one authorization and waits for newer matching display evidence before the next command. The wizard pauses for physical candidate confirmation, restores automatically only after a positive answer, then pauses again for physical restored confirmation. A serial reconnect or an observed change to a different identified model invalidates the entire active session and discards all report evidence, so different hardware cannot continue or relabel it.

The reviewed First Series Expert 1.3K-FA profile may propose reversible fan and two-bank A/B tests. The Expert 1.5K-FA Second Series fan profile follows its captured CONFIG-first topology; both fan profiles have physically verified apply and restoration evidence and are eligible for production fan control. Unknown models and F-KFA NORMAL/QUIET layouts remain topology-only; QUIET is never treated as high cooling. TX is latched immediately. TX, stale evidence, an unexpected screen, timeout, abort, transport failure, or safety preemption stops the session fail-closed; the wizard never retries blindly, restores OPERATE, or performs blind menu recovery.

The reporting wizard retains the Expert 2K-FA Third Series reversible evidence path on `Rel.26_03_24_A`. Production promotion is separately bound to exact model, topology, an exact operator-declared actual firmware allowlist (`Rel.26_03_24_A` or `Rel.08_06_26_A`), and STANDBY/RX. The original firmware has the complete reversible D1 report; the newer firmware has Justin's separate read-only confirmation of the unchanged top setup grid and FAN NOISE page/cursor topology, not a second complete apply/restore report. Second Series setup recognition accepts either input number.

For unfamiliar layouts, discovery may enter an exact highlighted fan candidate only when the live legend says `[SET]:CONFIRM`; `[SET]:CHANGE` stops before SET because it may write immediately. Once a candidate fan page is captured, the wizard sends no selector, SAVE, or DISPLAY command and retains exclusive actuation ownership until the operator physically returns the amplifier to a newer checksum-valid STANDBY home screen.

`menu-report.v2` reports can be previewed and downloaded locally. They include normalized rows and exact raw 8x40 character/attribute grids for hardware receipts. Ordinary failure, abort, and expiry retain an explicitly incomplete diagnostic report; reconnect or model change still invalidates report access. Incomplete reports cannot be uploaded. Completed-report upload requires explicit consent and defaults to the public receive-only collector at `https://expert-amp-menu-reports.sociallabs.workers.dev/v1/menu-reports`, so testers do not need to configure an internal endpoint. Override it with `-menu-report-collector-url` or `EXPERT_AMP_MENU_REPORT_COLLECTOR_URL` for development or self-hosting; pass an empty command-line value to disable uploads. Common IP, URL, email, callsign, and serial-device patterns are redacted, session tokens are omitted, and operators must review the local preview before consenting to upload.

### Documentation

Start here:

- [Raspberry Pi install guide](docs/INSTALL_PI.md)
- [Windows installation guide](docs/INSTALL_WINDOWS.md)
- [Architecture](docs/ARCHITECTURE.md)
- [Display accessibility and passive capture](docs/DISPLAY_ACCESSIBILITY.md)
- [Protocol notes](docs/PROTOCOL.md)
- [Node-RED integration guide](docs/integrations/node-red.md)
- [Screenshot/reference index](docs/reference/screens/README.md)
- [Release readiness checklist](docs/release/READINESS.md)
- [Changelog](CHANGELOG.md)

### Build release artifacts

```bash
VERSION=v0.5.4 CHANNEL=release packaging/scripts/build-release.sh
```

The release helper builds Linux ARM64, ARMv7, AMD64, and macOS ARM64 by default, injects build metadata, and copies the sample config plus systemd unit into `dist/` with `SHA256SUMS`. Build from a clean, reviewed commit into an empty output directory; see the [release checklist](docs/release/READINESS.md) for verification and publication boundaries. Set `TARGETS="linux/arm64"` for a Pi-only development build.

[Code signing policy](docs/CODE_SIGNING.md)

## License

MIT. See [LICENSE](LICENSE).
