# Motus

**Vilnius mobility observatory · 1.0.0**  
**Go 1.27 · SQLite · Bootstrap · Leaflet · GPLv3**

Motus turns real public transport data into an independent urban observability
dashboard. Vehicle observations, route geometry, schedule-offset measurements
and local activity history are derived from JUDU's open data. There is no
simulation engine, synthetic demonstration mode or substituted example data in
the running application.

## Data sources and provider conditions

Motus reads the two feeds published by
[SĮ Susisiekimo paslaugos (JUDU)](https://judu.lt/atviri-duomenys/).

| Feed | URL | Use |
| --- | --- | --- |
| Real-time GPS CSV | https://stops.lt/vilnius/gps_full.txt | Vehicle positions, reported speed and signed schedule offset |
| Static GTFS ZIP | https://www.stops.lt/vilnius/vilnius/gtfs.zip | Stops, routes, shape geometry and trip-to-route matching |

The GPS CSV is the real-time format linked by JUDU's official open-data page;
Motus does not require the separate GTFS-Realtime protobuf endpoint.
Static GTFS is parsed directly from the archive without filesystem extraction.

**Before operating Motus**, read the provider's
[current terms](https://judu.lt/wp-content/uploads/2022/03/Duomenu-naudojimo-salygos-lt.pdf)
and any subsequent revisions linked on the open-data page. As reviewed for this
release, the terms require correct source identification, keeping published
information up to date, following provider changes, and providing your contact
details to the provider by email (section 4.3.4, info@vilniustransport.lt).
They also include other obligations covering information notices and
third-party rights. The `-accept-terms` option is your acknowledgement that
you will comply with the applicable terms; it does not send an email or
register you with JUDU. Do not start a public or private deployment without
addressing the provider's requirements. Motus is not an official JUDU product.

The dashboard displays the provider name and attribution links. The GPLv3
license covers Motus source code, not the underlying provider data or separately
licensed libraries. No provider data archive or vehicle snapshot is included
in the source release.

## Quick start on Fedora

Requirements:

- Go 1.27 or compatible newer Go toolchain
- outbound HTTPS to the JUDU feeds
- a modern browser
- Node.js 20+ only if running the frontend tests

SQLite is embedded through the pure-Go `modernc.org/sqlite` driver. A separate
SQLite daemon, database server or C compiler is not required for normal builds.
Go downloads the pinned dependencies on the first build.

```bash
go mod download
make build
./motus -version
# After satisfying the provider terms:
./motus -accept-terms
```

Open **http://127.0.0.1:8090/**.

Alternatively:

```bash
go run . -accept-terms
```

The HTTP service starts immediately on loopback. GPS and GTFS retrieval happens
in the background. Until a successful upstream response arrives, the page says
that data is unavailable or awaiting retrieval — there are no invented vehicles
or historical values.

## Architecture

```text
JUDU GPS CSV ─────► bounded HTTP client ──► validated GPS parser
                                                 │
JUDU GTFS ZIP ────► bounded ZIP / CSV parser ─────┤
                                                 ▼
                                      consistent observations
                                         │               │
                                  SQLite aggregate     JSON / CSV API
                                  sample history         │
                                         └───────────────┘
                                                        │
                                       Bootstrap + Leaflet dashboard
```

- **Backend:** Go standard library, pure-Go SQLite driver; local HTML/CSS/JS
  and library assets embedded into the executable.
- **Collection:** independent GPS and GTFS refresh loops without overlapping
  requests; bounded response sizes; request timeouts; conditional GTFS refresh.
- **Storage:** SQLite in WAL mode for aggregate observation history; validated
  static GTFS archive cache. No persistent individual vehicle tracks.
- **Presentation:** locally bundled Bootstrap 5.3.8 and Leaflet 1.9.4, custom
  dark mobility-console style, Canvas history chart. No browser CDN, basemap
  tile requests, tracking scripts or geolocation permission.
- **Deployment:** loopback-only Go service, directly usable or reverse-proxied by
  Apache. The application does not require PHP or Node.js at runtime.

The map displays actual GTFS route shapes, optional stop positions, and
vehicle reports. There is deliberately **no street basemap**: the transport
geometry is the geographic layer. Pan, zoom, fit, route/mode filtering, vehicle
popups and stop toggling work without contacting any external map tile
service. The browser only requests assets and data from the local Motus server.

## Dashboard

- Fresh vehicle position counts by bus, trolleybus and other reported modes.
- Distinct observed routes, guarded against matching the same short route
  number across different transport modes.
- Mean reported speed (includes valid zero readings) and mean absolute
  provider-reported schedule offset, with contributing measurement counts.
- Separate feed reachability, last retrieval, newest measurement, age cutoff,
  duplicate and rejected-record information.
- Real map geometry, searchable vehicle table, mode and route filters,
  optional stale position display, table pagination and vehicle focus.
- Activity chart of aggregate observations accumulated by this installation.
- JSON snapshot and CSV vehicle exports. CSV text fields are protected against
  spreadsheet formula injection; numeric values retain their original sign.

## Data interpretation

GPS longitude and latitude are integers in millionths of a degree. Motus
validates them within a generous Vilnius-area envelope (54–56° N, 24–27° E).
Malformed positions are rejected rather than moved, corrected or invented.
A valid row is identified by its source transport mode and public fleet number;
duplicate records retain the newest known measurement.

The upstream `MatavimoLaikas` field carries a time-of-day, not a calendar date.
Motus interprets this as seconds since local midnight in `Europe/Vilnius`,
anchored to the provider's HTTP Last-Modified timestamp when usable, otherwise
to receipt time. The closest valid wall-clock candidate around midnight or the
repeated daylight-saving transition hour is selected. This date inference is
necessarily limited: if the feed supplies a repeated old time-of-day without a
trustworthy modification date, exact age cannot be guaranteed. An inferred
timestamp is not a GPS-provided full timestamp.

By default, a position is considered **fresh** if no more than 120 seconds old
and not more than 30 seconds ahead of the observation clock. Age is recalculated
on each API read even when the source becomes unavailable. Missing or invalid
measurement times stay unknown. Fresh-only summaries are counts of observed
fresh positions, not proof of the total operating fleet, occupancy or passenger
volume. A successful header-only response does not imply zero operating
vehicles. An upstream failure retains last accepted data and exposes failure
state; its measurements continue to age.

The upstream `NuokrypisSekundemis` value is shown as a signed reported schedule
offset. Motus does not assume which sign indicates lateness or earliness,
does not compute predicted arrivals, and does not infer delays from GPS
locations. The absolute mean uses only available, valid offsets. The source
fields can change; parsing assumes the header semantics confirmed in this
release.

The static archive supplies route labels, stop points and actual trip shape
geometry. Exact GTFS trip matching takes priority; fallback by transport mode
and short route name is accepted only if unique. Missing or ambiguous matches
are not invented. GTFS route type 800 maps to trolleybus; type 3 and extended
bus types 700–799 map to bus. Static GTFS refresh defaults to 30 minutes using
HTTP validators, with the last known archive retained on failure. Motus is not a
journey planner and does not parse the full stop-times timetable for arrival
predictions.

## History semantics

Each accepted fresh GPS observation is summarized in the local SQLite database.
The latest fresh measurement timestamp acts as the unique record key. Frozen
or repeated data does not generate another history point. The database retains
aggregate counts and sample-weighted speed/offset summaries, not historical
individual vehicle positions. The default retention is seven days; old entries
are removed when a valid observation is committed. A disconnected provider
does not create new history. No history is prepopulated.

History requests are grouped into bounded minute-aligned time buckets
(approximately 360 per requested window). The plotted count is the **mean
fresh observed vehicles per bucket**, and gaps are left blank. Missing speed or
offset measurements remain JSON null rather than zero. Browser timestamps are
formatted in Europe/Vilnius; JSON and CSV carry UTC timestamps.

## Configuration

```text
-listen           127.0.0.1:8090    loopback listener
-state-dir        .motus            private runtime state
-interval         30s               GPS refresh (30s–5m)
-gtfs-interval    30m               static archive refresh (15m–24h)
-stale-after      120s              position freshness threshold (30s–15m)
-retention        168h              history window (1h–168h)
-gps-url          official GPS HTTPS endpoint
-gtfs-url         official GTFS HTTPS endpoint
-accept-terms     acknowledge provider conditions
-version          print version
```

Both feed URLs must be HTTPS URLs without embedded credentials. Keep your
state directory outside any public web root. The embedded web server serves
only application assets and read-only APIs, never the state directory.

## HTTP API

All endpoints are relative to the application root, so subdirectory reverse
proxy deployments work without changing frontend code.

| Endpoint | Description |
| --- | --- |
| `GET api/state` | Provider status, latest snapshot and metrics, static network metadata |
| `GET api/network` | Current GTFS route, stop and shape information |
| `GET api/history?hours=6` | Locally recorded aggregate history (1–168 hours) |
| `GET api/vehicles.csv` | Latest vehicle observation CSV including freshness flags |

The API is read-only. JSON and CSV no-cache responses contain null or empty
arrays for unavailable values. The application never sends commands to
transport equipment or writes to JUDU. The bundled frontend JavaScript does not
evaluate upstream text as HTML.

## Apache deployment

The included `deploy/motus.service` example uses a dynamic systemd service
account and a private state directory. Review it before installation and
satisfy provider conditions before starting the service.

```bash
make build
sudo install -m 0755 motus /usr/local/bin/motus
sudo install -m 0644 deploy/motus.service /etc/systemd/system/motus.service
sudo systemctl daemon-reload
sudo systemctl enable --now motus
sudo systemctl status motus
```

To expose the dashboard through an existing Apache virtual host, review the
example in `deploy/motus-apache.conf`. Add it to the appropriate virtual host;
it assumes Apache has mod_proxy and mod_proxy_http available.

```apacheconf
RedirectMatch 302 ^/motus$ /motus/
ProxyPass        /motus/ http://127.0.0.1:8090/ connectiontimeout=5 timeout=35
ProxyPassReverse /motus/ http://127.0.0.1:8090/
```

```bash
sudo apachectl configtest
sudo systemctl reload httpd
```

Visit the host's `/motus/` path. On an enforcing SELinux system, if Apache
cannot connect to the loopback backend, examine AVC logs and your existing
proxy policy. The common `httpd_can_network_connect` boolean permits broad
outbound connections from httpd; enable it only when appropriate for your
site policy. Do not disable SELinux. No new public port is required.

Use your existing TLS virtual host and access controls for public deployments.
A public instance should also be protected according to your capacity and
provider-use requirements. Motus contains no user authentication system.

## Source layout

```text
motus-1.0.0/
├── main.go
├── go.mod / go.sum
├── internal/
│   ├── feed/       bounded HTTP and header-driven GPS CSV decoder
│   ├── gtfs/       ZIP validation and static GTFS parser
│   ├── observe/    metrics, snapshots and recalculated freshness
│   ├── collector/  refresh loops, provider health, and static cache
│   ├── store/      SQLite aggregate history
│   └── web/        JSON, CSV and embedded asset router
├── web/
│   ├── index.html
│   └── assets/
│       ├── motus.css
│       ├── app.js, data.js, map.js, chart.js
│       └── vendor/  pinned Bootstrap and Leaflet distributions
├── tests/          dependency-free Node tests for frontend helpers
├── deploy/         systemd unit and Apache example
├── Makefile
├── CHANGELOG.md
├── THIRD-PARTY.md
└── LICENSE
```

## Validation

```bash
make test
make test-web
make vet
```

The Go tests include parser, timestamp, duplicate, malformed-data, ZIP,
enrichment, aggregate, SQLite persistence, history retention, upstream failure,
static cache, conditional fetching and API fixtures. Test fixtures use invented
identifiers and minimal geometry solely for automated verification; they are
never served by the application. Frontend tests exercise filtering, route
identity, missing-value handling, history gaps, map geometry selection and DOM
bindings. No npm dependency installation is required.

A live provider smoke test on Go 1.27.5 successfully collected GPS observations
and static route geometry and exercised the HTTP state, network, history and CSV
endpoints. Full browser rendering and Apache deployment remain to be verified
on the target Fedora machine.

## License

Motus is distributed under the GNU General Public License, version 3.
See LICENSE and THIRD-PARTY.md. JUDU data remains governed by its own terms.
