# Privacy policy

Expert Amp Server will not transfer information to other networked systems
unless specifically requested by the user or the person installing or operating
it. There is no automatic telemetry, update check or background report upload.

The server responds to clients on its configured listeners. Dashboard, API,
WebSocket and optional raw pass-through clients can receive amplifier data and
may control the equipment. Keep access limited to trusted devices. Local logs,
settings and downloaded reports are not automatically sent to the project.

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

Start the server with `-menu-report-collector-url=` to disable uploads entirely;
local downloads still work. To use your own destination, set that flag to the
full endpoint or set `EXPERT_AMP_MENU_REPORT_COLLECTOR_URL` to a nonempty URL.
An empty environment variable selects the default, not opt-out. HTTPS is required
except for loopback testing; redirects are not followed. A different collector
has its own data handling policy.

The separate `display-capture` developer utility makes HTTP GET requests to the
server selected by its operator. It does not run as part of the server.
