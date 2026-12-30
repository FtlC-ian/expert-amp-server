# Install on Windows

Download the Windows x64 installer (`expert-amp-server_v0.5.4_windows_setup.exe`)
from the project's GitHub Releases page, and check it against `SHA256SUMS` from
the same release if you like. Run it and approve the Windows administrator prompt.
This early release is not signed: SmartScreen may say **Windows protected your
PC** or **unrecognized app**. If you trust the download's source, choose **More
info**, then **Run anyway**. Do not bypass your organization's security policy.

Keep the suggested installation folder. The checkbox **Allow other devices on
my home network (Private networks only)** is checked by default. It lets your
phone or another computer reach the dashboard when Windows considers your
network Private. It never opens access on Public networks. Uncheck it for
PC-only use. Use a trusted home/station network; this app has no login and must
not be exposed to the internet.

Open **Expert Amp Server Dashboard** from the Start menu, or visit
<http://localhost:8088/>. The server runs in the background, including after
Windows starts; you do not need to keep a terminal open.

## Connect the amplifier

Connect the amplifier's USB control cable. In the dashboard's **Settings** tab,
choose its **COM port**, save, and press **Restart Server**. Leave the baud rate
at its default unless your amplifier needs a different rate. If you get **access
denied**, close KTerm or any other program using that same COM port, then try
again. Only one program can hold the control port at a time.

**Assert DTR during normal operation** and **Assert RTS during normal
operation** now default to off so an amp does not power straight back on after
shutdown. Telemetry works with both off; **Wake** uses
its own control-line pulse, then normal ingest reopens with your settings.
Upgrades preserve explicit saved values, including `true`. For an existing
installation, uncheck both in **Settings**, save, and **Restart Server**.

For phone access, connect the phone to the same trusted network and open
`http://YOUR-PC-IP:8088/`, replacing `YOUR-PC-IP` with the PC's local network
address. The Private-network checkbox must have been enabled. The Start menu
shortcut always uses port 8088; if you change the listen port in Settings, use
that new port in your browser instead.

If phones or other LAN devices cannot reach the dashboard, check the PC's
network profile: **Settings > Network & internet > Ethernet or Wi-Fi > Network
profile type > Private**. Only make this change on a trusted home/station
network. The firewall rule is Private-only by design; do not open it to Public
networks. Tailscale is usually classified as Private, so it may work even while
the Ethernet or Wi-Fi profile is Public.

## Upgrade or remove

Run the newer installer over the existing installation. It stops the service,
replaces the application, keeps your settings, and starts the service again.

To remove it, use **Settings → Apps → Installed apps → Expert Amp Server →
Uninstall**. This stops and removes the service and its firewall rule. Settings
and logs stay in `C:\ProgramData\Expert Amp Server` so a later installation can
reuse them. Delete that folder yourself only if you no longer want those files.

## Troubleshooting and maintainer notes

Logs live in `C:\ProgramData\Expert Amp Server\logs`: `server.log` and one
rotated file, each normally at most 5 MiB. Settings live in `config.json` in the
parent folder. The service runs as **LocalService** and has modify permission
on this ProgramData folder, not Program Files.

Windows service restart uses a fresh process and SCM recovery (two-second
delay), including recovery on a reported non-crash failure. Restart still uses
that fresh-process mechanism. Serial Stop now cancels, closes the port, and waits
for reader, write, and contact workers with bounded close/join waits. Waiting
for the lifecycle mutex (an in-flight wake or serial open) is not yet covered by
Stop's timeout; bounding that acquisition is an accepted follow-up. Live wake
retires the current handle and joins its reader/writes before opening the exclusive
wake handle; ingest is excluded from reopening throughout wake, including its
open retries, and resumes only after wake closes its handle or fails. Windows
wake retries busy/access-denied opens at most ten times, 150 ms apart, within
the request deadline or three-second default wake-transport timeout, allowing
FTDI's post-close release to settle. Linux/macOS retain their single wake-open
attempt. Failed ingest opens are retried with backoff (capped at ten seconds on
Windows), including busy/access-denied
failures. Consecutive identical ingest errors are logged once; changed errors
are logged while retries continue. Normal Stop-Service and signal-driven Windows
shutdown report a clean stop and do not trigger recovery, including when an API
restart is pending; deliberate API restart without shutdown still reports failure
to request SCM recovery. Interactive Windows runs still exit on API restart, just
like interactive Linux/macOS runs. The binary does not install or remove services.

Build the installer on Windows with Inno Setup 6.7.4. From the repository root,
pass `/DBuildVersion=v0.5.4`, `/DNumericVersion=0.5.4.0`, and
`/DBinaryPath=<absolute path to the Windows x64 executable>` to `ISCC.exe`
followed by `packaging/windows/expert-amp-server.iss`. Derive the numeric value
for your release version with `go run ./packaging/tools/winversion -version v0.5.4 -numeric`.
For example, from PowerShell:

```powershell
$version = 'v0.5.4'
$numeric = go run ./packaging/tools/winversion -version $version -numeric
& ISCC.exe "/DBuildVersion=$version" "/DNumericVersion=$numeric" "/DBinaryPath=C:\path\to\expert-amp-server.exe" packaging/windows/expert-amp-server.iss
```
Use an isolated, elevated Windows runner for install, version, restart,
stop/start, upgrade/config preservation, and uninstall checks. This
does not prove access to a real amplifier's COM port under LocalService or the
experimental DTR/RTS wake pulse; those still need hardware validation.
The shutdown decision has unit coverage for a signal-driven stop before SCM's
Shutdown control arrives; a real Windows reboot remains a hardware acceptance
check, not something the installer smoke job proves.
