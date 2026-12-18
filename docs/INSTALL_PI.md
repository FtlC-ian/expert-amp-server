# Raspberry Pi install notes

These notes describe the current known-good shape for running `expert-amp-server` on a Raspberry Pi or similar Linux host near the SPE Expert amplifier. This is not a polished public installer yet; it is the handoff path to make the current deployment repeatable.

## Assumptions

- The amp is connected to the Pi with a USB serial adapter.
- The Pi is on the same trusted LAN as the browser, Node-RED, or other clients.
- The service is reachable only from the trusted station LAN, VPN, firewall, or reverse proxy you control. It is not exposed directly to the public internet.
- You have a built Linux binary named `expert-amp-server` for the Pi architecture.
- You have a persistent config file path, for example:

```text
/var/lib/expert-amp-server/config.json
```

Use a path appropriate for the target host; do not rely on the development default `config/expert-amp-server.json` for a service install. A starter config lives at [`packaging/config/config.example.json`](../packaging/config/config.example.json).
The default service examples listen on `:8088` so another shack PC can open the UI at `http://radio-host:8088/`. That is intentional. HTTP and optional raw TCP have no built-in authentication; raw TCP is unencrypted and WebSocket origins are unrestricted. Restrict access to trusted operators. A VPN or reverse proxy is not automatically an authorization boundary.


## Build a Pi binary

From a development machine, the repeatable release helper is:

```bash
VERSION=$(git describe --tags --always) CHANNEL=dev packaging/scripts/build-release.sh
```

By default it writes artifacts to `dist/` for Linux ARM64, Linux ARMv7, Linux AMD64, and macOS ARM64. Override `TARGETS` or `OUT_DIR` when needed:

```bash
TARGETS="linux/arm64" OUT_DIR=/tmp/expert-amp-release packaging/scripts/build-release.sh
```

For one-off manual builds, use Go directly:

```bash
GOOS=linux GOARCH=arm64 go build -o /tmp/expert-amp-server-linux-arm64 ./cmd/server
```

For 32-bit Pi targets, use `GOOS=linux GOARCH=arm GOARM=7`. The production box used during development is 64-bit ARM.

## Copy to the Pi

Official release assets are raw binaries, not archives: select `expert-amp-server_v0.5.2_linux_arm64` for a 64-bit ARM Pi or `expert-amp-server_v0.5.2_linux_arm_v7` for ARMv7. Download `SHA256SUMS`, `config.example.json`, and `expert-amp-server.service` from the same release. In that directory, check the files you downloaded before installing (a full `sha256sum -c SHA256SUMS` requires every listed file):

```bash
grep -E ' (expert-amp-server_v0\.5\.2_linux_arm64|config\.example\.json|expert-amp-server\.service)$' SHA256SUMS | sha256sum -c -
cp expert-amp-server_v0.5.2_linux_arm64 expert-amp-server
chmod +x expert-amp-server
```

Checksums detect corruption, not publisher authenticity; the current release convention does not provide detached signatures.

Example:

```bash
scp /tmp/expert-amp-server-linux-arm64 pi-user@radio-host:/home/pi-user/expert-amp-server.upload
ssh pi-user@radio-host 'mv /home/pi-user/expert-amp-server.upload /home/pi-user/expert-amp-server && chmod +x /home/pi-user/expert-amp-server'
```

## Configure serial access

Set the serial port in the JSON config or in the Settings tab after first launch. Prefer stable `/dev/serial/by-id/...` paths rather than `/dev/ttyUSB0` because USB device order can change.

Example serial path from the development station:

```text
/dev/serial/by-id/usb-FTDI_FT232R_USB_UART_XXXXXXXX-if00-port0
```

The service user must be able to open the serial device. On many Linux systems that means adding the user to the `dialout` group or running under a service account that already has serial permissions.

Key config fields for a live amp setup are represented in [`packaging/config/config.example.json`](../packaging/config/config.example.json). Copy it, then edit `serialPort` for the target host.

`serialAssertDTR` and `serialAssertRTS` now default to `false` when absent, and
the starter config explicitly sets both to `false`. Holding the lines asserted
can power some amps straight back on after shutdown; telemetry works with both
off. Existing explicit `true` or `false` values are preserved. To disable them
on an existing install, uncheck **Assert DTR during normal operation** and
**Assert RTS during normal operation** in **Settings**,
save, and restart the server. The systemd unit does not override these settings.
**Wake** opens a separate port and pulses the lines, then ingest reopens with
the configured values.

### Network serial and SPE-LAN-UNIT

Prefer direct USB where practical. If using an SPE-LAN-UNIT, use firmware 1.0.7 (check `http://<unit>/version`); later versions are untested. For network serial bridges, follow the README's [`serialAssertDTR` / `serialAssertRTS` guidance](../README.md#quick-start-for-local-development).

[Justin's A/B report](https://github.com/FtlC-ian/expert-amp-server/issues/14#issuecomment-7137023626) and [raw logs](https://gist.github.com/w9fyi/392c451c256d8728ee8a51199f1bc147) establish:

- Firmware 1.0.3 did not answer `0x90` status polls over TCP 7388, leaving the server without protocol-native status, so fan policy and overtemperature standby could not act.
- On one unit with an EXPERT 2K-FA `Rel.08_06_26_A` in STANDBY/RX, firmware 1.0.7 returned 100/100 status and display responses in each A/B arm, byte-identical to direct USB. Median first-byte latency was about 75 ms for status and 148 ms for display, versus about 8-10 ms over USB; the worst LAN case was 270 ms.
- The server on 1.0.7 reported `status-poll` provenance and available automatic controls. One SmartSDR for Mac passthrough lease of about four minutes over that path tapped 331 status frames, with overtemperature standby reported paused during the lease. Availability is not proof of actuation.

Still unverified: the previously reported roughly 23-minute stall on an open TCP 7388 session, concurrent unit web UI (`/ws`) and TCP 7388 use, fan-policy navigation over the LAN unit, and transmit operation. Gates depend on fresh native evidence and action-specific checks, not the transport label. If a session stops delivering status and display frames, contact expires; stale native status cannot authorize fan policy or overtemperature standby. This report is not hardware qualification.

## Run manually

```bash
/home/pi-user/expert-amp-server -config /home/pi-user/expert-amp-server-config.json
```

The release helper injects version metadata automatically. Local/dev builds report `dev`; that is fine for hand testing, but public test binaries should carry a useful version or commit.

Then open:

```text
http://radio-host:8088/
```

Useful sanity checks:

```bash
curl http://127.0.0.1:8088/api/v1/status
curl http://127.0.0.1:8088/api/v1/runtime/snapshot
curl http://127.0.0.1:8088/api/v1/settings
curl http://127.0.0.1:8088/api/v1/version
```

A healthy live setup should report a serial source, recent contact, and protocol-native status when the status poll path is working.

`/healthz` returns `ok` and HTTP 200 when the process is running. It also includes an `X-Expert-Amp-Version` header. It does not confirm serial connection or data flow; use `/api/v1/status` for that.

## Service wrapper expectation

The app can request a clean runtime restart through the UI/API, but it does not install or manage the host service itself. A real install should run the binary under a host supervisor such as `systemd`, Home Assistant add-on supervision, Docker, or another local service manager.

The repo includes a starter systemd unit at [`packaging/systemd/expert-amp-server.service`](../packaging/systemd/expert-amp-server.service). It is intentionally conservative and assumes:

- binary: `/usr/local/bin/expert-amp-server`
- config: `/var/lib/expert-amp-server/config.json`
- service user/group: `expert-amp`
- serial access through supplementary group `dialout`

Adjust those paths and names for the target machine before installing.

### Minimal systemd install

Create the service user and config directory:

```bash
sudo useradd --system --home /var/lib/expert-amp-server --shell /usr/sbin/nologin expert-amp
sudo mkdir -p /var/lib/expert-amp-server
sudo chown expert-amp:expert-amp /var/lib/expert-amp-server
sudo usermod -a -G dialout expert-amp
```

Install the binary, config, and unit:

```bash
sudo install -m 0755 expert-amp-server /usr/local/bin/expert-amp-server
sudo install -m 0644 expert-amp-server.service /etc/systemd/system/expert-amp-server.service
sudo cp config.example.json /var/lib/expert-amp-server/config.json
sudo chown expert-amp:expert-amp /var/lib/expert-amp-server/config.json
sudo systemctl daemon-reload
sudo systemctl enable --now expert-amp-server
sudo systemctl status expert-amp-server
```

Use the service manager's logs for startup/debug output, for example:

```bash
journalctl -u expert-amp-server -f
```

The unit uses `Restart=always`, so `POST /api/v1/runtime/restart` causes the process to exit cleanly and systemd brings it back automatically. With the default `RestartSec=5`, the UI/API may be unavailable for a few seconds during restart; that is expected. For an intentional shutdown, use `sudo systemctl stop expert-amp-server`.

Explicit, consented uploads of sanitized Menu Debug reports use the project's public receive-only collector by default. No systemd setting is required. To use a different collector, add the full endpoint to the service environment and restart:

```ini
Environment=EXPERT_AMP_MENU_REPORT_COLLECTOR_URL=https://collector.example/v1/menu-reports
```

The report is not uploaded unless the operator explicitly checks the consent box and clicks Upload Report. To disable upload support entirely, add `-menu-report-collector-url=` to the service's `ExecStart` command. Local JSON report download remains available without a collector.

Common gotchas from the first radio-host smoke test:

- If another manually-started `expert-amp-server` process is already listening on `:8088`, stop it before enabling the systemd unit.
- Preserve or copy the known-good config into `/var/lib/expert-amp-server/config.json`; otherwise the service may start in setup/fixture mode instead of talking to the amp.
- Leave `serialBaudRate` at the server's `115200` default—the vendor-documented maximum—unless communication fails. One field-tested 2K-FA installation only communicated reliably at `57600`, so that is a confirmed troubleshooting fallback rather than a model-wide requirement.
- Match `amplifierTemperatureUnit` to the amplifier SET menu before enabling temperature monitoring or fan automation. The protocol sends unitless numbers, while all server thresholds are canonical Celsius.
- Make sure the service user can open the FTDI serial device. If status stays fixture-derived or serial contact is false, check group membership and the `/dev/serial/by-id/...` path first.
- `RestartSec=5` means a clean restart request is not instant. Give systemd a few seconds before deciding the service failed.
- `/healthz` only proves the process is up. Use `/api/v1/status` to confirm live serial and protocol-native contact.

## Upgrading an existing service

Verify the selected release binary and its metadata before use. Back up the existing binary and persistent config (including server-owned fan receipts), stop the service through its supervisor, install the replacement binary, and start the service again. **Do not overwrite an existing config with `config.example.json`** or reinstall an unchanged service unit just to upgrade. Check `/api/v1/version`, logs, and `/api/v1/status` after restart; `/healthz` alone is not serial-health evidence. Preserve the previous binary/config for rollback; no hardware validation is implied by a successful process start.

Raw passthrough stays disabled unless explicitly configured. It requires a configured serial port and polling other than `off`; listener changes require restart. By default, explicitly disarm automatic fan control and overtemperature standby before connecting, and re-arming during a lease returns 409. Alternatively, set `rawPassthroughAllowWhileArmed: true` (default false, live without restart). Saved settings remain armed across the lease and any crash or reboot; nothing is suspended or restored. Both controls are inert while leased, and `pausedForLease` names them in raw-passthrough diagnostics, status and its WebSocket. Arming during the lease is allowed with this opt-in. Turning it off affects the next admission, not the active lease. After disconnect, only the first fresh direct status poll can re-enable control, subject to all existing safety gates.

With the opt-in on, the only overtemperature protection while leased is the amplifier's own firmware stepdown. An unattended lease can run indefinitely. Raw TCP is unauthenticated and unencrypted. Restrict the raw listener (`:7388` by default) separately from HTTP to trusted operators. Contact includes identical accepted display arrivals; content sequence/timestamps remain unchanged for identical screens. Do not use contact/provenance alone as permission to actuate.

## Button and wake caveats

Normal front-panel button actions use:

```text
POST /api/v1/actions/button
```

`POST /api/v1/actions/wake` exposes the experimental DTR/RTS control-line wake path. It is separate from `POST /api/v1/actions/button` because wake is not a document-backed front-panel button frame.

Do not treat `on` as a normal button command. The current implementation keeps `back`, `on`, and `standby` blocked on the normal button endpoint. Hardware wake behavior still needs broader confirmation across real amps and cabling setups.

## Public testing checklist

Before handing this to another user, verify:

- binary starts under the intended service manager
- `/api/v1/version` shows the expected release/build metadata
- config file path is explicit and persistent
- serial path uses `/dev/serial/by-id/...`
- service user can access the serial device
- Watch UI loads from another machine on the LAN
- `/api/v1/status` reports recent serial contact
- display mirror updates
- Operator layout shows sane power/SWR/band/antenna/input state
- normal button actions return success only when the serial transport is actually available
- wake behavior is documented honestly as experimental and hardware-dependent

### Display-only temperature judgement

VoiceOver and other watchers can read `displayTemperatureWarning.state` and
`pausedForLease` from status or its WebSocket. The warning uses existing
`temperatureWarningC` and `temperatureTripC`, updated live, even if safety
monitoring is disabled. `disabled` means no thresholds; `unavailable` means no
recent temperature. Check its `provenance`: `passthrough-tap` is display-only,
not server-side overtemperature protection. `pausedForLease` names armed but
inert controls and disappears when none are paused.

### Optional raw client idle timeout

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
