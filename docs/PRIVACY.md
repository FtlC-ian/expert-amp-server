# Privacy policy

Expert Amp Server does not collect automatic telemetry or upload reports in the
background. The dashboard can check GitHub for new versions, as described below.
The server itself does not contact GitHub for updates.

The server responds to clients on its configured listeners. Dashboard, API,
WebSocket and optional raw pass-through clients can receive amplifier data and
may control the equipment. Keep access limited to trusted devices. Local logs,
settings and downloaded reports are not automatically sent to the project.

## Dashboard update check

By default, the dashboard checks for a new stable release when you open it in a
regular Front Panel or Operator view. Your browser, not the server, requests
`https://api.github.com/repos/FtlC-ian/expert-amp-server/releases/latest`.
GitHub receives your browser's IP address and normal HTTPS request information,
such as its browser type. The check sends no amplifier readings, station labels,
settings or reports. It sends no credentials or referring page address. See
[GitHub's privacy statement](https://docs.github.com/en/site-policy/privacy-policies/github-general-privacy-statement).

The browser remembers the result and time in local storage for 24 hours, including
failed attempts. Each browser profile and dashboard address has its own cache;
clearing browser data also clears it. Kiosk and read-only displays do not check,
and development or pre-release server builds do not check. A small notice links
to a newer stable release. Dismissing it hides that version until a newer one is
found. Nothing is downloaded or installed automatically.

To stop checks, open **Settings → Advanced Serial**, clear **Check GitHub for new
versions (once a day)** and save. The persisted setting is
`"updateCheckEnabled": false` in `config.json`; it defaults to `true` when absent.
It takes effect without a server restart. When it is off, the dashboard makes no
update request to GitHub, even if a previous result is cached. A request already
sent cannot be taken back. Reload other open dashboards after changing it.

## Optional Menu Debug report

The upload destination is configured by default; **consent is off by default**.
Finishing a session, previewing it or downloading JSON does not upload it. Review
the preview, check the consent box and click **Upload Report** to send it. An API
client can also request upload with explicit consent, the session token and
current revision. Only a completed session with capability evidence is eligible.
The server blocks duplicate successful uploads for that session; a failed request
can be retried.

The server sends a JSON POST to
`https://expert-amp-menu-reports.sociallabs.workers.dev/v1/menu-reports`
unless the operator changes the collector. Maintainers use these reports to
review amplifier menu behavior and reproduce it in tests. Reports include:

- schema and server versions, amplifier model and firmware, phase and completion;
- tested capabilities and profiles, original and candidate settings, apply and
  restore checks, actions, purposes, screen transitions and verification times;
- timestamped LCD evidence including rows, screen fingerprints and types,
  selections, values, save/standby indicators, setup layout and potentially
  exact 8×40 character and attribute grids.

Session tokens are omitted. The server filters common identifying patterns in
text, but display contents can still be distinctive. Do not upload if you are
uncomfortable sharing them. The User-Agent includes the server version. Like
any HTTPS service, the host can see connection metadata such as your public IP.
The collector briefly uses the IP address for rate limiting. It stores the report, its identifier and receipt time for
maintainer review in Cloudflare D1, not request headers or IP addresses. There
is no promised deletion schedule. See [Cloudflare’s privacy policy](https://www.cloudflare.com/privacypolicy/).

Set `"menuReportUploadsEnabled": false` in the server's `config.json` to disable
uploads entirely, regardless of the collector flag or environment variable.
This persisted setting defaults to `true` for new and existing configurations;
it only permits the optional upload workflow, never supplies consent. The
dashboard disables upload controls and explains the opt-out; the API refuses
uploads. Local previews and downloads still work. The Windows installer shows
this privacy notice and offers **Allow optional diagnostic report uploads (nothing
is sent unless you choose to send a report)**, checked by default. It writes the choice
before starting the service and preserves any existing explicit setting on
upgrade. When a choice is already saved, the installer hides the upload task
and explains that it will keep that choice. To change it, open **Settings →
Advanced Serial → Allow optional diagnostic report uploads** in the dashboard
and save. Changing this setting takes effect immediately. Silent installation applies the default task choice; use
`/TASKS="!diagnosticuploads"` to opt out on a new install. An existing explicit
setting still takes precedence. The equivalent for Linux/Raspberry Pi (including
a future .deb package) is the same `config.json` setting.

The settings API currently has no authentication, so trusted LAN clients can
change the upload and update-check settings. Restrict access to trusted devices; per-report
consent is still required. Authentication is a separate follow-up, not a security
guarantee supplied by the installer choice.

Alternatively start the server with `-menu-report-collector-url=` to disable
uploads. To use your own destination, set that flag to the
full endpoint or set `EXPERT_AMP_MENU_REPORT_COLLECTOR_URL` to a nonempty URL.
An empty environment variable selects the default, not opt-out. HTTPS is required
except for loopback testing; redirects are not followed. A different collector
has its own data handling policy.

The separate `display-capture` developer utility makes HTTP GET requests to the
server selected by its operator. It does not run as part of the server.
