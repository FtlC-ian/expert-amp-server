# Changelog

## v0.5.4 - 2026-12-30

Update notice release.

### Added

- The dashboard now tells you when a newer version is out. Once a day, your browser checks GitHub for the latest stable release and, if it is newer than the version you are running, shows a small notice linking to the release page. You can dismiss it until the next version comes out. Nothing is downloaded or installed automatically. Kiosk and read-only displays never check, and development or pre-release builds never show the notice.
- **Check GitHub for new versions (once a day)** in **Settings → Advanced Serial** turns the check on or off. It is on by default. The check shares your browser's IP address with GitHub and sends no amplifier data. See the [privacy policy](docs/PRIVACY.md).

### Upgrade notes

- From v0.5.4 on, the dashboard can tell you when a newer version is out, so you no longer have to watch for releases yourself. It only does this if the update check is on in Settings and you open the dashboard in a regular Front Panel or Operator view. Kiosk and read-only displays never check.
- The Windows installer and executable are still not code-signed, so SmartScreen may warn about an unrecognized app.

## v0.5.3 - 2026-12-29

Signed macOS build and Windows installer privacy release. Windows files are still not code-signed.

### Added

- Release builds now come from GitHub Actions in this public repository, with `SHA256SUMS` and GitHub build attestations for every file. See the [code signing policy](docs/CODE_SIGNING.md) for how to verify a download.
- The Apple silicon macOS binary is signed with a Developer ID and notarized by Apple, so macOS opens it without the quarantine workaround. Tested on an Apple silicon Mac with an Expert 1.3K-FA over USB.
- The Windows installer shows a privacy notice for the optional menu report upload and lets you turn uploads off. The choice is saved as `menuReportUploadsEnabled` and kept on upgrades. When it is off, the dashboard and API refuse to send menu reports. See the [privacy policy](docs/PRIVACY.md).
- The Windows server executable and installer now carry the product name and version, shown in the file's Properties.

### Upgrade notes

- `menuReportUploadsEnabled` defaults to on when absent, matching earlier behaviour. A report is still only sent when you enable Menu Debug and choose to send one.
- The Windows installer and executable are still not code-signed, so SmartScreen may warn about an unrecognized app.

## v0.5.2 - 2026-12-18

Windows installer release. Tested on bare-metal Windows 11 with an Expert 1.3K-FA over USB (FTDI): live status, dashboard restart, automatic reconnect, reboot and wake handoff.

### Added

- Add a Windows x64 installer (`expert-amp-server_v0.5.2_windows_setup.exe`). It runs the server as a background service under the low-privilege LocalService account, with delayed automatic start at boot. It adds a Start menu dashboard shortcut and an optional Private-network-only firewall rule for phone and LAN access. Upgrades keep settings; uninstall removes the service and firewall rule and keeps settings and logs. See [docs/INSTALL_WINDOWS.md](docs/INSTALL_WINDOWS.md).
- Add Classic, Glance and Strip read-only displays, kiosk and night modes, and model-specific meter ranges. Front Panel and Operator still allow control in kiosk mode.

### Changed

- `serialAssertDTR` and `serialAssertRTS` now default to off when absent. Holding these lines high made some amplifiers power straight back on after being switched off; the separate **Wake** action still pulses them when you want to power on. The server also requests the lines low when it opens the port, and still connects normally through serial bridges and virtual ports that don't support these lines.

### Fixed

- On Windows, wake no longer fails with "Serial port busy": live reading now releases the port and waits for its workers before the wake opens it, and reading resumes automatically afterwards.
- On Windows, a system shutdown is now a clean service stop instead of a reported failure that made Windows restart the service while shutting down.
- Fixed a rare problem where closing a raw serial passthrough connection could leave the amplifier's serial port in use, so the next connection or command was refused.

### Upgrade notes

- The new DTR/RTS default only applies when the settings are absent. If your saved config already contains `"serialAssertDTR": true` or `"serialAssertRTS": true` (for example because you saved the Settings page before), they stay on. In **Settings**, untick **Assert DTR during normal operation** and **Assert RTS during normal operation**, save, and restart the server if you want the new behaviour.
- The Windows installer is not code-signed yet, so SmartScreen may warn about an unrecognized app.
- If phones or other computers can't reach the dashboard on Windows, Windows has probably marked the network as Public. The firewall rule only opens on Private networks; see the Windows install guide.

## v0.5.1 - 2026-11-24

Armed passthrough, client idle timeout, and display temperature warning release, with updated SPE-LAN-UNIT transport evidence. No new hardware qualification is claimed.

### Added

- Add `rawPassthroughAllowWhileArmed`, disabled by default, to admit raw leases and allow arming during a lease without changing saved automatic fan control or overtemperature standby settings (#53). It takes effect live at admission; disabling it leaves an active lease alone. Report armed controls in `armedControls` and armed but inert controls in `pausedForLease` at `GET /api/v1/raw-passthrough`, with the same paused list in status and its WebSocket. After disconnect, existing fresh direct-poll gates resume control without any suspend/restore state.
- Add `displayTemperatureWarning` to status and its WebSocket, with existing `normal`/`warning`/`trip` vocabulary, displayed sensor provenance, and the configured temperature warning/trip thresholds. Missing or stale readings report `unavailable`; absent thresholds report `disabled`. This live display-only judgement works on tapped lease telemetry without granting actuation authority, latching, or changing `pausedForLease`.
- Add optional `rawPassthroughClientIdleTimeoutSeconds` (default 0, disabled; 3..86400 seconds otherwise). Only client bytes renew it. Changes require restart; timeout uses normal port reclaim and reports `lastReleaseReason: "client-idle-timeout"`. Low values can disconnect quiet clients.
- Document [SPE-LAN-UNIT firmware 1.0.7 transport evidence and unverified cases](docs/INSTALL_PI.md#network-serial-and-spe-lan-unit). Unlike tested 1.0.3, it answered native status polls on one unit in STANDBY/RX; this does not qualify fan navigation or transmit operation.

### Fixed

- Keep raw passthrough actuation leases non-preemptible by safety (#53). A hot in-flight direct poll defers without spending the overtemperature no-retry latch; only fresh direct polling after reclaim can resume control. An existing safety hold refuses raw admission without retiring the live serial port.

### Upgrade and security notes

- With the opt-in on, the only overtemperature protection while a client holds the lease is the amplifier's own firmware stepdown. An unattended lease can run indefinitely. Raw TCP is unauthenticated and unencrypted; restrict access to trusted operators. The default refusal while armed and HTTP 409 on arming during a lease are unchanged unless explicitly opted in.

## v0.5.0 - 2026-10-05

Raw passthrough and display-contact/concurrency corrective release. No new hardware qualification is claimed.

### Added

- Add an optional raw serial-over-TCP passthrough mode, disabled by default, that leases the amplifier's serial link to a single external client (for example SPE Expert Controller) over the LAN. While a client is connected the server sends zero serial bytes of its own and forwards bytes verbatim in both directions; on disconnect it reclaims the port and resumes polling automatically. A second concurrent client is rejected rather than queued, and a session refuses to start while an automatic transaction is already driving the amplifier.
- Passively observe the amplifier→client direction during a lease and expose the result with a distinct `passthrough-tap` provenance, so the dashboard and API keep tracking the amplifier without overstating what the server knows. Tapped status is merged for display and becomes stale normally when the external client stops polling, but is refused as authority by overtemperature standby, fan policy, and every other server actuation path. There is no byte injection, no response swallowing, and no command/reply correlation.
- Refuse a passthrough session while automatic fan control or overtemperature standby is armed. The connection is closed without a byte being written, because the raw socket carries the amplifier's stream and nothing else: the client sees a clean EOF, or `ECONNRESET` if it wrote first. The reason, naming each control that must be disarmed, reaches the operator through the server log and `GET /api/v1/raw-passthrough` rather than on the socket. Server-side automatic controls are never silently suspended for the duration of a lease and never automatically restored afterwards; an operator who chooses passthrough does so knowing those controls are unavailable.
- Report passthrough state at `GET /api/v1/raw-passthrough`, including which armed controls are currently blocking a session, whether tapped telemetry is still fresh, and whether the server currently owns the serial port.

### Fixed

- Keep display contact fresh on every successfully decoded live display arrival, including identical frames (#48). Runtime `displayReceivedAt` tracks arrival separately from content `sequence`/`updatedAt`; cached polls, fixture changes, malformed frames, and retired-session frames do not renew contact. Canonical status uses the later eligible contact and expires `recentContact` after five seconds. This does not promote display or tapped provenance into safety authority.
- Keep open status WebSockets aligned with that contact clock and clock-driven expiry using bounded one-second re-resolution, without emitting display-change events for identical frames (#48).
- Serialize runtime Store publication with subscriber removal and channel closure (#50), preventing send-on-closed-channel panics and preserving sequence order under concurrent updates; slow subscribers retain bounded latest-value delivery.
- Refuse server button and wake writes with HTTP 409 while a raw passthrough client holds the serial port, instead of blocking on a lock held for the client's entire connection. `SendWake` takes `writeMu` before `lifecycleMu` and runs under the actuation coordinator's mutex, so waiting there would have wedged every actuation path — including overtemperature safety — until the external client disconnected.
- Stop serving the pre-lease status-poll reading as canonical status once a passthrough lease begins. A lease stops the server's own polling, so a client that forwards display frames but never asks for `0x90` — measured behavior of Expert Controller Plus, in receive and under transmit alike — left `/api/v1/status` and `/api/v1/alarms` reporting pre-lease temperature, SWR, TX and output level labelled `provenance: "status-poll"` with `recentContact: true`, for a reading nothing was refreshing. The retained frame is now invalidated as the lease starts and canonical status falls back to display-derived state until a tapped `0x90` or the first poll after the lease supersedes it. Internal fan, monitoring, menu-debug and write gates were never affected — they test provenance and contact themselves — so this corrects what the API reports, not what the server acts on.
- Publish status authority transitions to `/api/v1/status/ws`. `StatusState` decided what to broadcast from whether the retained status bytes changed, but a passthrough lease changes which source is authoritative without changing a byte: invalidating the retained frame published nothing at all, and the first poll after a lease -- byte-for-byte identical when the amplifier is sitting still -- lifted that invalidation without publishing either. A client connected before the lease therefore kept the pre-lease `status-poll` payload for the life of a display-only lease, and could stay on display-derived state after it ended, whenever the decoded display was static enough to produce no events of its own. Both transitions now wake subscribers whether or not the bytes moved. `GET /api/v1/status` and `GET /api/v1/alarms` answered correctly throughout, and no internal gate was affected: fan policy, overtemperature standby, menu debug and the serial write gates test provenance and contact themselves.
- Report `automaticControlsAvailable` as true while the passthrough listener is idle and the server owns the serial port. It previously read false in every state, including when passthrough was disabled outright. It describes port ownership only: true does not mean a control is enabled or armed, which is what `blockedByArmedControls` reports.
- Expire tapped status back to display-derived state once the external client stops refreshing it. A tapped `0x90` outranked newer display telemetry for as long as the lease lasted, however old it had become, and then took its freshness from the display timestamp -- so `/api/v1/status` and `/api/v1/alarms` could report a stale tapped temperature as `provenance: "passthrough-tap"` with `recentContact: true` while a newer display-derived reading sat underneath it. This is the "becomes stale normally" behavior the passthrough entry above already claimed; it is now true. A live tap is still preferred, and `status-poll` is unaffected -- it is refreshed by the server's own polling, whose age `recentContact` already reports truthfully. Actuation was never involved: fan policy, overtemperature standby and menu debug refuse tapped provenance outright.
- Refuse `POST /api/v1/settings` with HTTP 409 when it would arm automatic fan control or overtemperature standby while a raw passthrough client holds the serial port. The update was previously accepted and persisted, leaving a control that read back as armed while the active lease refused every serial write it would have made. The refusal is decided inside the same boundary that claims the port, so an update can no longer race session setup and commit "armed" into a session being established at that moment. Disarming is never blocked, and no other setting is affected.
- Stop a scheduled poll from wedging passthrough lease acquisition. `BeginRawPassthrough` held `writeMu` while retiring the live session and waiting for the read loop to unwind, but a read loop that has reached a scheduled poll needs that same mutex before it can unwind -- so the two waited on each other until the retire timed out and refused a client that should have been admitted. The transition is now marked under `writeMu` and the mutex released before anything waits: the parked poll acquires it, observes the flag, fails closed, and that failure is what ends the session the retire is waiting for.
- Subscribe `/api/v1/status/ws` before sending its first payload. The handler resolved and sent, then subscribed, so an authority transition published in that gap -- which spans a JSON marshal and a socket write -- reached nobody, and with a static display nothing else ever woke the socket. A client that connected as a lease began could serve the wrong authority for the life of the connection.
- Treat `rawPassthroughEnabled` and `rawPassthroughListenAddress` as restart-requiring in the settings reply. The passthrough controller is built once from the startup snapshot, so changing either updates what is persisted and nothing about what is running; the reply previously said only "settings saved".
- Explain why raw passthrough is unavailable instead of reporting a bare "disabled". `GET /api/v1/raw-passthrough` now names the setting that won, and reports `enabled: false` with `listenerAvailable: false` and the bind error when the listener could not bind, rather than describing an enabled listener no client can reach. `enabled` is documented as configured *and running*, so a listener that never bound was never enabled; `listenerAvailable` and `note` are what distinguish it from a passthrough the operator turned off.
- Reject `rawPassthroughEnabled` together with `pollingMode: "off"` at `POST /api/v1/settings` with HTTP 400, in every spelling that is stored as `off` — the candidate is judged in its normalized form, so `"OFF"` and `" off "` are refused rather than accepted and then saved as the state they were refused for. No serial source is created with polling off, so passthrough had nothing to lease: the combination saved cleanly and then reported itself unavailable. It is refused at the point it would be created, and documented as a prerequisite in the README and the served OpenAPI. A configuration already on disk still starts, deliberately — a conflict that one request can fix should not become a boot failure that takes overtemperature standby with it — and is explained by `note` as before.
- Serialize the whole `POST /api/v1/settings` transaction. The handler read the current settings before reading the request body, which is network I/O of unbounded duration, so a slow or stalled request merged its change onto a snapshot other writers had moved past. Three things followed: an automatic control could be re-armed underneath a live passthrough lease, because both the stale value and the merged one read armed and the armed-controls check compares the two; concurrent updates silently overwrote each other's fields; and the "restart required" reply was computed against settings that were already out of date. The body is now decoded outside every lock, and the read, merge, validation, arming decision and commit all happen inside one boundary held against both other settings updates and passthrough session setup.
- Re-resolve `/api/v1/status/ws` on a bounded timer so status that expires on the clock reaches an open socket. Tapped status stops being authoritative once it is older than the contact window, and `recentContact` ages out the same way, but both are decided inside `Resolve` and neither publishes anything when it happens. A client whose lease produced one tapped `0x90` and then nothing, against a static amplifier screen, kept the expired `passthrough-tap` payload indefinitely while `GET /api/v1/status` had already fallen back to display-derived state. The socket now rechecks once a second and sends only when the payload actually changes.

### Upgrade and security notes

- Raw passthrough (#46) remains off by default. Before using it, explicitly disarm automatic fan control and overtemperature standby; they cannot act while an external client owns the serial port and are not automatically restored. Re-arming during a lease is refused. Listener settings require restart.
- HTTP and raw TCP are unauthenticated; raw TCP is unencrypted and WebSocket origins are unrestricted. Restrict access to trusted operators; neither LAN placement nor a VPN/reverse proxy implies application authorization.
- `recentContact`, `lastContactAt`, and source/provenance describe observations, not command acknowledgement or permission to actuate. Integrations must distinguish display content changes from link contact and retain their own freshness and safety gates.

## v0.4.9 - 2026-09-09

### Added

- Promote guarded production fan control for the exact `EXPERT 2K-FA` Third Series topology and operator-declared actual firmware `Rel.26_03_24_A` or `Rel.08_06_26_A` (#34). Hardware QUIET maps to logical Normal; hardware NORMAL maps to high cooling (`contest`).
- Require fresh protocol-native STANDBY/RX, checksum-valid same-session LCD waypoints, the raw active-value marker, exact SAVE evidence, and a newer verified STANDBY home after the controller's SET-on-SAVE write. Active navigation may complete directly at home if the brief STORING screen is missed; any observed STORING screen must match the exact Third Series layout. Passive front-panel receipt reconciliation requires the complete same-session fan → SAVE → exact STORING → newer STANDBY home sequence. Never send DISPLAY or an OPERATE/STANDBY command on this profile.

### Evidence and limitations

- Original firmware has the complete reversible D1 report; newer firmware has separate read-only confirmation of unchanged setup/FAN NOISE topology, not a second complete apply/restore report.
- The tested SPE-LAN1.0.3 socket path does not provide the native status required by these gates. Use a transport that demonstrably supplies fresh native status; model or firmware labels alone do not authorize writes.

## v0.4.8 - 2026-08-31

Actuation-coordination safety release.

### Added

- Allow the exact operator-declared Third Series Expert 2K-FA firmware values `Rel.26_03_24_A` and `Rel.08_06_26_A` on the existing model-, topology-, and STANDBY/RX-bound production fan path. Empty, mistyped, case-variant, or other firmware values advertise no modes and send no amplifier commands; the newer firmware evidence is limited to a read-only confirmation of unchanged setup and FAN NOISE topology.

### Fixed

- Prevent wake/serial-lifecycle lock inversions from deadlocking Menu Debug lease acquisition, stale lease release, or the synchronous overtemperature callback. Wake now reserves actuation without holding the coordinator mutex across serial I/O; safety defers without latching, retries on a newer authoritative status poll after wake, and then preempts.
- Bind every successful automatic-actuation acquisition to an opaque lease instance. Same-named owners can no longer acquire concurrently, and an idempotent stale release cannot clear a newer owner’s reservation.

### Validation

- Verified the full Go suite, race detector, vet, repeated coordinator concurrency tests, and repeated serial wake deadlock regressions.

## v0.4.7 - 2026-08-28

### Added

- Add a candidate-only Expert 2K-FA Third Series reporting workflow bound to the exact model, reviewed setup topology, and firmware `Rel.26_03_24_A`. The guarded test runs hardware NORMAL → QUIET → NORMAL only from verified STANDBY/RX, records raw LCD evidence, requires physical apply and restore confirmation, and never sends DISPLAY or changes OPERATE/STANDBY.
- Add narrowly scoped startup-verification recovery for the reviewed First Series 1.3K-FA and Second Series 1.5K-FA top-level setup grids. A failed verification may send DISPLAY once only from an exact eligible setup waypoint with fresh STANDBY/RX evidence; it remains failed and latched until explicitly cleared.
- Recognize protocol identifier `15T` as `EXPERT 1.5K TAURUS` without assuming or enabling any Taurus menu-navigation profile.
- Retain a bounded fan-policy diagnostic trace of up to 32 verified semantic LCD waypoints, plus one-shot DISPLAY recovery attempt and origin fields, without storing raw LCD content or changing navigation behavior.

### Fixed

- Keep unified `both` polling fair after delayed serial reads so status and display requests continue alternating without catch-up bursts or starvation.
- Preserve explicit `false` values for `serialAssertDTR` and `serialAssertRTS` across settings responses, config rewrites, unrelated settings saves, and restarts while retaining the existing `true` default for absent fields.
- Preserve fixed-column display telemetry values containing spaces, such as `80 m` and `90 F`, without shifting ANT, CAT, output-level, SWR, or temperature fields.
- Accept ordinary repeated LCD spaces in reviewed setup labels such as `RX  ANT` while continuing to reject changed labels, split highlights, controls, Unicode separators, and unsafe SAVE matches.
- Accept the reviewed Second Series setup topology on either INPUT 1 or INPUT 2 without weakening model or layout binding.
- Surface bounded collector validation errors, keep transient report loading and recovery retryable, improve terminal announcements and Menu Debug accessibility, and prevent cross-model, reconnect, stale-evidence, or ambiguous-screen data from authorizing a candidate transaction.

### Validation and scope

- The Third Series candidate completed one physically confirmed NORMAL → QUIET → NORMAL evidence run, but production 2K-FA fan control remains excluded pending the separate production-path hardware gate in draft PR #34.
- The First Series Expert 1.3K-FA and Second Series Expert 1.5K-FA remain the only production fan profiles on `main`.

## v0.4.6 - 2026-08-12

Built-in Menu Debug report collector release.

### Added

- Include the public receive-only Menu Debug collector URL in official builds so operators can explicitly upload completed, sanitized reports without configuring an environment variable.
- Keep upload opt-in through an explicit consent checkbox and one-shot action; incomplete reports remain local-only, and the collector has no amplifier-control route.
- Preserve the existing environment-variable and command-line overrides for development, self-hosting, or complete upload opt-out.

### Validation

- Verified the full Go suite, collector TypeScript and Vitest checks, live collector health, embedded build metadata, release assets, and SHA-256 checksums before publication.

## v0.4.5 - 2026-08-03

Expert 1.5K-FA production fan-control release.

### Added

- Promote the hardware-verified Expert 1.5K-FA Second Series CONFIG-first fan profile for display-verified NORMAL and CONTEST control.
- Retain production support for the First Series Expert 1.3K-FA while leaving F-KFA and unknown layouts blocked before value changes or SAVE.

### Safety hardening

- Bind every menu and OPERATE write to the exact live serial session, amplifier model, expected operating state, and RX status.
- Discard callbacks from retired serial sessions before they can affect navigation, recovery, passive SAVE evidence, or verified policy receipts.
- Bind persisted verified fan-policy receipts to the amplifier model and clear them after model or serial-session replacement.
- Fail closed if the connected amplifier changes, including between two otherwise supported models.

### Validation

- Promote the 1.5K profile from a complete, physically confirmed NORMAL → CONTEST → NORMAL guarded report.

## v0.4.4 - 2026-08-03

Complete fan-only Menu Debug report corrective release.

### Fixed

- Finalize the built-in wizard report immediately after successful fan restoration confirmation instead of silently continuing into unrelated bank discovery.
- Keep bank topology available only to API clients that deliberately request it.

### Safety

- Preserve one authorization and one newer display receipt per amplifier command, fail closed on TX or stale state, refuse incomplete uploads, and never blindly retry or restore OPERATE.

## v0.4.3 - 2026-08-02

Automatic guarded Menu Debug and retained diagnostics release.

### Changed

- One explicit **Start Guarded Test** now runs discovery and the frozen apply plan automatically while preserving one authorization and one newer matching LCD receipt per command.
- Positive physical candidate confirmation starts the separately guarded automatic restore; physical restored confirmation remains mandatory.
- The wizard shows the current transaction, command, expected screen, and display-evidence wait state instead of requiring a Continue click for every command.
- Reports now use `menu-report.v2`. Ordinary failure, abort, and expiry retain an explicitly incomplete local diagnostic report; incomplete reports cannot be uploaded.

### Safety hardening and fixes

- A single session runner spans discovery, apply, and restore with an atomic queued-work handoff, preventing overlapping runners and dropped restore starts.
- Any observed TX is latched immediately even if a later RX frame arrives before the runner polls again.
- Abort is serialized with final command dispatch and cancels queued runner work before returning.
- Transport errors stop immediately, and returned failure views now reflect the stored terminal state.
- Reconnect and model changes still invalidate the entire session and destroy all report evidence.
- The Node-RED guide explicitly rejects blind fixed command sequences, including the proposed 13-command Expert 1.5K-FA macro.

## v0.4.2 - 2026-08-01

Menu Debug identity-binding corrective release.

### Safety hardening and fixes

- Frozen reviewed Menu Debug plans now retain the exact amplifier model that selected the profile.
- Plan installation, apply/restore entry, and every planned action authorization fail closed if the live model changes after discovery.
- Protocol status and checksum-valid LCD evidence are bound to the live serial session that produced them; reconnects invalidate both until the replacement session supplies fresh evidence.
- Reviewed plans and one-write authorizations freeze that session generation, and the transport atomically refuses a different or status-unconfirmed port.
- A reconnect now invalidates every active Menu Debug session and any retained capability report, so replacement-session evidence cannot complete, contaminate, download, upload, or relabel prior-amplifier evidence.
- Sanitized reports now include the optional reviewed `setupTopology` classification used for candidate-profile selection.

## v0.4.1 - 2026-08-01

Evidence-selected fan-profile and topology-binding release.

### Added

- A candidate Expert 1.5K-FA Second Series Menu Debug profile based on its captured CONFIG-first SET-menu topology.
- Profile identity, setup topology, supported fan values, and production/candidate capabilities in Menu Debug reports and API responses.
- Cross-family regression coverage and a production First Series discovery-to-plan test.

### Safety hardening

- Production fan writes now require both the reported model and the exact promoted SET-menu topology; model names or similar labels alone cannot authorize a write.
- Only the hardware-verified First Series Expert 1.3K-FA profile is promoted for production fan control.
- The Second Series 1.5K-FA profile remains candidate-only until an operator physically verifies both NORMAL to CONTEST apply and restoration to NORMAL.
- Unknown, ambiguous, cross-paired, and F-KFA NORMAL/QUIET layouts remain topology-only and cannot change a value or SAVE; QUIET is never interpreted as high cooling.
- Setup-family identity and ordered waypoints remain bound through the complete reviewed transaction.

### Validation

- The First Series 1.3K-FA completed display-verified Menu Debug and production override NORMAL to CONTEST to NORMAL cycles, returning to STANDBY/RX with fan automation and manual override disabled.

## v0.4.0 - 2026-07-31

Guarded menu discovery, compatibility reporting, and serial recovery release.

### Added

- A disabled-by-default, 10-minute Menu Debug & Reporting session in Settings with memory-only tokens and revision-protected actions.
- Reviewed reversible NORMAL/CONTEST fan and Bank A/B test profiles for the confirmed First Series Expert 1.3K-FA layouts.
- Topology-only capture for unrecognized models and layouts; unknown screens never inherit a value-changing or SAVE profile.
- Sanitized `menu-report.v1` preview/download plus explicit one-shot upload to a separately configured receive-only HTTPS collector.
- Serial reconnect diagnostics and coordinated wake/reconnect handling.

### Safety hardening and fixes

- Every wizard write requires fresh protocol STANDBY/RX and a newer checksum-valid LCD receipt; the server sends at most one reviewed command before waiting for new evidence.
- TX, stale evidence, unexpected screens, timeout, or safety preemption stop the wizard fail-closed. It never performs blind menu recovery or restores OPERATE.
- A completed, display-verified Normal fan override can be cleared while arming the wizard without sending an amplifier command. CONTEST, pending, failed, or uncertain state still blocks arming.
- Added server-only recovery for failed fan transactions after the operator returns the amplifier to a fresh STANDBY/RX home screen.
- Fixed hidden verification controls, repeated LCD polls during actions, fan-selector advancement, and Bank SAVE confirmation handling.
- Serial write timeouts now retire the uncertain serial session and reconnect instead of leaving it reusable.
- Menu reports are isolated to the currently armed session, hostname-shaped firmware metadata is rejected, and the uploader refuses collector redirects.
- Failed fan recovery now remains latched and retains its actuation lease if the cleared state cannot be persisted.

### Known caveats

- Menu Debug remains experimental and disabled by default. Other model/layout combinations are topology-only until explicitly reviewed.
- The reviewed bank profile requires the exact two-bank A/B layout with Bank A active at the start.
- Do not transmit or enable OPERATE during a session. Sampled RX gates cannot eliminate the physical race before an unexpected PTT event.
- Session tokens expire after 10 minutes and are lost on page reload or server restart.
- Upload is available only when an HTTPS collector endpoint is configured; local JSON download remains available without it.
- The HTTP service remains unauthenticated and belongs only on a trusted station LAN or VPN.

## v0.3.1 - 2026-07-30

Corrective documentation and Node-RED integration release.

### Fixed

- Allowed the checked-in Node-RED Backlight On/Off tiles through the shared action router instead of silently rejecting their documented action names.
- Corrected serial guidance: `115200` remains the server default and vendor-documented maximum; `57600` is a confirmed troubleshooting fallback on one field-tested 2K-FA, not a model-wide requirement.

## v0.3.0 - 2026-07-30

Fan control, temperature safety, and cross-model field-test release.

### Added

- Display-verified manual Fan Boost, Fan Normal, Fan Auto, and EEPROM-backed Verify operations.
- Optional timed Fan Boost, with the timer starting only after CONTEST mode is verified.
- Disabled-by-default automatic fan cooling with configurable Celsius thresholds and hysteresis.
- Separately armed, state-gated overtemperature standby protection.
- Persistent fan-policy receipts that remain explicitly stale until live verification after restart.
- Canonical temperature-unit handling for amplifiers configured in Celsius or Fahrenheit.
- Direct vendor-documented backlight on/off actions.
- Stable Node-RED mappings for power level, power watts, SWR, PA voltage/current, and temperature.

### Changed

- Fan transactions temporarily enter verified STANDBY when required, pause all writes during TX, and restore OPERATE only when the controller owned the transition.
- Serial button and wake fallbacks now honor the configured baud rate.
- One 2K-FA installation is documented as field-confirmed for core server operation at the `57600` troubleshooting fallback; fan-menu compatibility remains experimental.
- The OpenAPI document now reflects the v0.3.0 API surface.

### Fixed

- Fixed Node-RED arc gauges that were present but never wired to status data.
- Fixed ANT SWR incorrectly mirroring ATU SWR even when `antennaSwr` was available.
- Fixed Backlight On and Backlight Off cycling the display page instead of sending their documented commands.
- Fixed Fahrenheit-configured amplifiers being interpreted as Celsius by monitoring and fan thresholds.
- Fixed brief `STORING DATA!` screens being missed between display polls after a verified SAVE.

### Safety and compatibility notes

- Fan control is hardware-confirmed on a First Series Expert 1.3K-FA. Test manual Fan Boost before enabling automatic control on another model.
- Set `amplifierTemperatureUnit` to match the amplifier SET menu before enabling temperature-based features; the protocol itself is unitless.
- Automatic fan cooling and overtemperature standby remain disabled unless explicitly enabled.
- The server is for a trusted station LAN and has no built-in authentication.

## v0.2.0 - 2026-04-28

Second public release, focused on real field-test feedback, serial polling reliability, and operator UI polish.

### Added

- Unified serial polling mode with a single polling interval and deterministic display/status scheduling.
- Station label settings for the built-in UI:
  - panel model / callsign label
  - input labels for inputs 1-2
  - antenna labels for antenna ports 1-6
- LCD flag diagnostics from GetLCD display frames.
- Front Panel LEDs driven from checksum-valid LCD flag data.
- Operator view SET/Menu and TUNE indicators driven from checksum-valid display websocket LED flags.
- Support for SPE Expert 1.5K-FA field reports in README wording.

### Changed

- Default polling cadence now uses the unified polling model rather than separate display/status clocks.
- Display websocket refreshes are quieter and avoid repeated no-op refreshes when frame metadata is value-identical.
- Node-RED example flow and docs were tightened after clean-import testing.
- Routine snapshot update logging is quieter; poll errors still log.
- Front-panel model fallback no longer lies as `1.3K`; it now falls back to generic `SPE` unless a model or station label is known.

### Fixed

- Fixed interleaved display/status serial polling where display decoding could swallow trailing status responses.
- Fixed display refresh churn caused by value-identical LCD flag pointers comparing unequal.
- Fixed hardcoded 1.3K front-panel label behavior.
- Fixed manual front-panel changes not reliably appearing during early field testing on newer builds.
- Fixed checked-in Node-RED `ui_level` widget config so clean imports no longer crash.
- Fixed Node-RED Power On routing so it uses the experimental wake path rather than pretending to be a normal button action.

### Known caveats

- TX LCD flag mapping still needs a safe live capture before it should be treated as fully proven.
- Fan and bank menu traversal are not implemented as normal server operations; they need display-verified state-machine design before being exposed.
- Overtemperature protection policy is still future work.
- The HTTP API is intended for a trusted station LAN, not direct public internet exposure.

## v0.1.0 - 2026-04-24

Initial public release.

### Included

- Trusted-LAN web UI and API for SPE Expert amplifiers.
- Browser Front Panel and Operator layouts.
- SPE LCD display mirroring.
- Protocol-native status polling where available, with display-derived fallback.
- Documented HTTP/WebSocket API surfaces.
- Node-RED example dashboard based on the WB2WGH SPE Linear flow style.
- Raspberry Pi / Linux systemd install notes.
- Release build helper and sample config.
