# Expert Amp Server docs

This directory holds the detailed project documentation. Keep the root `README.md` short enough to orient a new radio operator; put install, protocol, architecture, and integration detail here.

## Start here

- [Windows x64 installation](INSTALL_WINDOWS.md): download the installer, open the dashboard, and connect the amp over USB.
- [Watch layouts and kiosk displays](UI.md)

- [`INSTALL_PI.md`](INSTALL_PI.md) — Raspberry Pi / radio-host install path, service unit, config, sanity checks, and caveats.
- [`PROTOCOL.md`](PROTOCOL.md) — SPE protocol notes, display-frame assumptions, protocol-native status authority, and action transport caveats.
- [`ARCHITECTURE.md`](ARCHITECTURE.md) — package layout, server data flow, endpoint map, and current implementation notes.
- [`DISPLAY_ACCESSIBILITY.md`](DISPLAY_ACCESSIBILITY.md) — fixed-width LCD text, contact/content clocks, and passive capture.
- [`SPE_APPLICATION_PROGRAMMERS_GUIDE.md`](SPE_APPLICATION_PROGRAMMERS_GUIDE.md) — curated vendor protocol reference, distinct from implemented guarded menu traversal.
- [`integrations/node-red.md`](integrations/node-red.md) — Node-RED dashboard integration guide and flow notes.
- [`release/READINESS.md`](release/READINESS.md) — release checklist for future tagged builds.
- [`reference/screens/`](reference/screens/) — screenshots used by docs and issues.

## Screenshot/reference assets

Use [`reference/screens/`](reference/screens/) for screenshots and visual evidence that support docs or issue discussions. Prefer small focused captures with descriptive filenames over giant unsorted dumps.

Do not commit private credentials, device serial numbers, LAN-only hostnames you do not want public, or screenshots with unrelated browser/chat content.
