# gpx-stats

A single, self-contained Go binary that computes statistics about a GPX file —
from the command line or through a small embedded web UI. **No database, no
server-side network calls, nothing stored.** The one command that goes online is
`gpx-stats elevation`, which you run explicitly to fill missing elevations from a
terrain model. See [Filling missing elevation](#filling-missing-elevation).

> The web UI now shows your track on a map. Map *backgrounds* are loaded by your
> browser directly from the tile provider, which can see the area you are
> viewing. Your GPX file and its statistics never leave the server. See
> [Privacy](#privacy).

## Demo

![gpx-stats demo](doc/demo.gif)

## Features

- **CLI**: pass a GPX path, get raw statistics as text (or `--json`), plus
  optional ASCII charts in the terminal.
- **Web UI**: `serve` starts a local page where you upload a GPX file — or drop
  it straight onto the map — and see the same statistics rendered with inline
  SVG charts. The file is processed in memory and is never saved.
- **Interactive map**: the recorded track is drawn over a choice of four free
  base layers (OpenStreetMap, OpenTopoMap, CyclOSM, Humanitarian), framed on the
  activity with start/end markers, and expandable to full screen. Every recorded
  point is drawn — the line is never simplified — and each recorded segment is
  drawn as its own line, so an interrupted recording never shows a line across
  ground you did not travel.
- **MVP statistics**: total distance (km), ascending and descending elevation
  (m), total / moving / pause time, number of pauses, average and moving speed
  (km/h), and per-kilometer splits (time + speed).
- **Activity identity**: the activity's name, type, recording device, and start
  and end times, read from the file and shown on every surface. See
  [Activity identity](#activity-identity).
- **Segment-aware**: a GPX file whose recording was interrupted is not treated as
  one continuous line. See [Segments](#segments).
- **Effort kilometers**: the flat distance that would cost the same effort as
  the hilly route, reported under both common conventions. See
  [Effort kilometers](#effort-kilometers).
- **Elevation filling**: `gpx-stats elevation` adds the missing `<ele>` to a
  route planner's export from a digital elevation model (by default EU-DEM 25 m,
  with SRTM 30 m filling its gaps). The file is otherwise left byte for byte as it was. See
  [Filling missing elevation](#filling-missing-elevation).
- **Safe by construction**: GPX is parsed with the standard library
  `encoding/xml`, which ignores DTDs and external entities, so XXE and
  entity-expansion ("billion laughs") attacks are neutralised. Input is bounded
  by a maximum size and track-point count.

## Build

```sh
go build -o gpx-stats ./cmd/gpx-stats
# or: task build
```

The binary embeds all web assets (its own stylesheet and fonts, the vendored
Leaflet library, HTML templates); copy it anywhere and run it offline.

## CLI usage

```sh
gpx-stats path/to/activity.gpx            # human-readable statistics
gpx-stats --json path/to/activity.gpx     # machine-readable JSON
gpx-stats --charts path/to/activity.gpx   # add ASCII elevation & speed charts
gpx-stats --version                       # build identity: version, commit, date, Go

# Tune pause detection (defaults: 0.1 km/h sustained for 2m0s)
gpx-stats --pause-speed 1.5 --pause-duration 15s path/to/activity.gpx

# Tune the elevation dead-band (default: 18 m); a small value counts every bump
gpx-stats --elevation-noise 5 path/to/activity.gpx
```

Errors are written to stderr with a non-zero exit code (1 runtime, 2 usage).

### Version

`--version` reports which build you are running, which is what a bug report needs from a
self-contained binary with no package manager behind it:

```
$ gpx-stats --version
  gpx-stats  0.4.0
  commit     96c9f3edee5d1bb1c655910e2a42b8b0d871144c
  built      2026-07-07T18:58:31Z
  go         go1.26.1 darwin/arm64
```

Released binaries carry the values stamped at link time. A binary you built yourself falls back,
per field, to the build information the Go toolchain embeds on its own — so `go build` of your own
tree reports a pseudo-version with the real commit and commit time, `go install ...@v0.4.0` reports
the tag but no commit, and anything neither source supplies reads `unknown`. The flag needs no file
argument and must come before the path.

### Terminal styling

The text output is grouped into sections, and its labels and values are aligned
in one column sized to whatever the file actually reports — a track with no
elevation gets a narrower report, not a padded one.

Section headings are shown in bold and units in dim **only when stdout is a
terminal**. Redirect or pipe the output and it is plain text, so nothing has to
strip escape sequences. Styling is bold and dim only: a hue that reads well on a
dark background is often invisible on a light one. To turn it off on a terminal
too, any of these works:

```sh
gpx-stats --no-color path/to/activity.gpx
NO_COLOR=1 gpx-stats path/to/activity.gpx
TERM=dumb gpx-stats path/to/activity.gpx
```

## Filling missing elevation

Route planners often export a GPX with no `<ele>` at all. gpx-stats then reports
elevation as unavailable, and D+, D−, effort kilometers and the profile go with
it. `elevation` fills the gaps from a digital elevation model served by
[Open Topo Data](https://www.opentopodata.org):

```sh
gpx-stats elevation route.gpx > route-ele.gpx    # enriched GPX on stdout
gpx-stats elevation -o route-ele.gpx route.gpx   # or into a file
gpx-stats elevation -w route.gpx                 # or update route.gpx itself
gpx-stats route-ele.gpx                          # D+, D− and effort are back

# Take every elevation from the DEM, not only the missing ones
gpx-stats elevation --replace -o route-ele.gpx route.gpx

# Another dataset, or your own Open Topo Data instance
gpx-stats elevation --dem-url https://api.opentopodata.org/v1/srtm30m route.gpx
gpx-stats elevation --dem-url http://localhost:5000/v1/eudem25m route.gpx
```

- **Only what is missing**: by default, only track points without `<ele>` are
  filled. A point that already has one keeps it. If the file mixes both, the
  command warns you: a device altitude and a DEM altitude can disagree, which
  leaves a step where they meet. `--replace` takes every elevation from the DEM.
- **The file is otherwise untouched**: each new `<ele>` is spliced into its
  `<trkpt>` as the first child, under the point's own namespace prefix. Every
  other byte (waypoints, names, extensions, comments, formatting) is copied
  unchanged, so a diff shows only the added elements.
- **The input changes only with `-w`**: without it, the input file is never
  modified, and `-o` refuses to name it. `-o` does overwrite an existing output
  file. `-w` writes the result back over the input *atomically*: a temporary
  file in the same directory, given the original's permissions, is renamed over
  it. The file is therefore either entirely old or entirely new, even if the run
  fails or is interrupted. A symlink is followed and its target updated. When
  there is nothing to fill, the file is not rewritten at all. `-w` keeps **no
  backup**: with `--replace`, the device's recorded elevations are gone for
  good, so copy the file first if you may want them back.
- **Altitudes as the DEM gives them**: no rounding, smoothing or thinning. Noise
  filtering belongs to the D+ computation (`--elevation-noise`), so the file
  keeps the true altitudes of summits and cols for any tool that reads it.
- **Coverage**: the default endpoint, `/v1/eudem25m,srtm30m`, answers from
  EU-DEM 25 m and falls back to SRTM 30 m only where EU-DEM has no value, in the
  same request. EU-DEM covers Europe only and masks the sea, so a route that
  starts on a beach would otherwise keep points with no elevation. SRTM fills
  those, and everything between 60°N and 56°S. Points where neither dataset has
  a value keep no `<ele>`, and the command reports how many there are.
  gpx-stats needs an elevation on *every* point, so it still reports elevation
  as unavailable for such a track. To use EU-DEM alone, pass
  `--dem-url https://api.opentopodata.org/v1/eudem25m`.
- **Pace and limits**: points are sent 100 per request, at one request per
  second, with a timeout and retries on every request. The public API allows
  1000 requests per day, about 100,000 points. A 400-point stage takes about
  4 s, and a ~40,000-point multi-day route about 7 minutes. If anything fails,
  nothing is written.
- **Privacy**: this command sends the track's coordinates to the DEM server
  (see [Privacy](#privacy)).

Waypoint and route-point (`<rtept>`) elevations are not filled.

## Effort kilometers

A hilly route costs more than its flat distance suggests. *Effort kilometers*
("km-effort") restate it as the flat distance that would cost the same effort.

Two conventions are in common use, so **both are reported and neither is
presented as the correct one** — pick whichever your club, race or training plan
already uses:

| Figure | Formula | Legend |
|--------|---------|--------|
| Effort km (climb) | distance + D+/100 | 100 m ascent = 1 km |
| Effort km (climb + descent) | distance + D+/100 + D-/300 | 100 m ascent = 1 km, 300 m descent = 1 km |

For a 10 km route with 500 m of ascent and 300 m of descent, they read **15.00**
and **16.00**.

### Effort kilometers per hour

Each convention is also reported as a rate, so two hilly outings are comparable
without dividing by hand. Plain `Avg speed` understates a climb-heavy activity
for exactly the reason effort kilometers exist; the effort rate does not.

Both time bases are shown, mirroring the existing `Avg speed` / `Avg moving
speed` pair:

| Figure | Divided by |
|--------|------------|
| Effort km/h (…) | elapsed time — pauses included |
| Moving effort km/h (…) | moving time — pauses excluded |

Rates need timestamps as well as elevation. A track carrying elevation but no
`<time>` still reports its effort kilometers; only the rates are unavailable.

Every figure appears in the CLI, in `--json` and on the web results page. The
block is grouped by convention, so one legend covers a convention's total and
both of its rates — here as an excerpt of `gpx-stats testdata/sample.gpx`:

```
Distance & elevation
  Total distance                         0.16  km
  Ascending elev.                          18  m
  Descending elev.                          0  m

Effort kilometers
  Effort km (climb)                      0.34
  Effort km/h (climb)                   10.12  km/h
  Moving effort km/h (climb)            10.12  km/h
    100 m ascent = 1 km
  Effort km (climb + descent)            0.34
  Effort km/h (climb + descent)         10.12  km/h
  Moving effort km/h (climb + descent)  10.12  km/h
    100 m ascent = 1 km, 300 m descent = 1 km
```

That sample has no pause, so its two time bases coincide. On a track with a real
stop they separate: `testdata/two_segments.gpx` spends 10 of its 10m40s standing
still, and reads 0.71 km/h elapsed against 11.32 km/h moving.

## Segments

A GPX file records a track as one or more `<trkseg>` blocks. A new segment starts whenever
recording was interrupted — you stopped the watch, drove to the next trailhead, and started it
again; or the device lost signal for a while.

**gpx-stats does not join those segments.** The straight line between the end of one and the start
of the next is not ground you covered, so nothing accrues across it: no distance, no elevation
gain, no kilometer split, and no line on the map. The gap's elapsed time is kept and, having no
distance, is detected as a pause — so moving time plus pause time still equals total time.

This is worth knowing because **it makes gpx-stats report a shorter distance than tools that
flatten the segments**. For `testdata/two_segments.gpx`, a ten-minute interruption during which the
device travelled ~7.8 km:

| | gpx-stats | joining the segments |
|---|---|---|
| Total distance | **0.13 km** | 7.93 km |
| Ascending elevation | **20 m** | 210 m |
| Moving time | **40s** | 10m40s |
| Effort km (climb) | **0.33** | 10.03 |

(Elevation figures at `--elevation-noise 1`: each segment climbs only 10 m, which the default 18 m
dead-band filters out entirely.)

Whenever a file holds more than one segment, the count is noted under the distance so the
difference is never a mystery:

```
  Total distance                          0.13  km
    2 segments; gaps between them are not counted
```

A single-segment file — which is nearly all of them — is completely unaffected.

## Activity identity

The file usually knows what it is. gpx-stats reads and reports it:

```
  Activity                              Sample Track
  Recorded by                           gpx-stats-test
  Start                                 2023-06-15 08:00:00 UTC
  End                                   2023-06-15 08:02:00 UTC
```

| Line | Read from | Notes |
|------|-----------|-------|
| `Activity` | the first `<trk><name>` | A file with several tracks is one activity, so one name is reported. |
| `Type` | the first `<trk><type>` | As recorded (`running`, `cycling`, …); not normalised. |
| `Recorded by` | the `<gpx creator="...">` attribute | The device or app that wrote the file. |
| `Start` / `End` | the first and last timestamped point | When the activity actually happened. |
| `File time` | `<metadata><time>` | When the **file** was written. Many exporters set this to the moment you downloaded it, which is why it is not called a date. |

Anything the file does not carry is reported as absent — `unavailable` in text, `null` in JSON, and
simply omitted on the web page. A file with no identity at all prints one line rather than five.

Times are shown in the terminal as `2023-06-15 08:00:00 UTC`. `--json` and the web page keep
RFC3339 (`2023-06-15T08:00:00Z`): a machine surface should stay parseable, a terminal should stay
readable. Only the presentation differs — no figure does.

Notes:

- **Ascent and descent come from one symmetric dead-band.** A single baseline
  moves only when elevation leaves ±`--elevation-noise` around it, so small ups
  and downs are ignored in both directions, and an out-and-back route reports
  exactly equal gain and loss. **Descending elevation (D-)** is reported in its
  own right, as a positive number.
- The **18 m default is calibrated**: on HRP stages with EU-DEM elevations
  (`testdata/hrp_j0*.gpx`), ascent and descent land within ±5 % of what
  iPhiGéNie reports for the same routes. Lower it to count smaller bumps.
- Effort needs only distance and elevation, so it is reported for tracks that
  carry **no timestamps** — where every time-based statistic is unavailable.
- A track with **no elevation data** shows `unavailable (no elevation data)` in
  text, `null` in JSON and `n/a` on the web page — never a misleading `0.00`.
- The figures describe the **whole activity**. Per-kilometer splits and the
  charts are unaffected.

## Web UI usage

```sh
gpx-stats serve --addr :8080
# open http://localhost:8080
```

Upload a GPX file — or drag one onto the map — to see the statistics, charts and
the route. Optional form fields override the pause and elevation-noise
thresholds, and a dropped file uses whatever values the form currently shows.
Nothing is persisted.

![Upload form: privacy notice, drop-target map, file picker, threshold fields](doc/screenshots/00-form.png)

The results page leads with the activity's identity, then the route on the map,
then every statistic as a tile — including both effort-kilometer conventions
with their legends:

![Results page: the route on OpenStreetMap above the statistics tiles](doc/screenshots/result-1.png)

### Charts

Below the tiles, the same three series the CLI draws in ASCII are rendered as
inline SVG, followed by the kilometer splits table.

![Elevation against distance](doc/screenshots/result-2.png)

![Elevation against elapsed time](doc/screenshots/result-3.png)

![Speed per kilometer, above the kilometer splits table](doc/screenshots/result-4.png)

### The map

The track is drawn over one of four base layers, switchable from the control in
the top-right corner:

| Layer | Attribution |
|-------|-------------|
| OpenStreetMap *(default)* | © OpenStreetMap contributors |
| OpenTopoMap | © OpenStreetMap contributors, SRTM; style © OpenTopoMap (CC-BY-SA) |
| CyclOSM | © OpenStreetMap contributors; tiles by CyclOSM, hosted by OpenStreetMap France |
| Humanitarian | © OpenStreetMap contributors; tiles by HOT, hosted by OpenStreetMap France |

All four are free and need no API key. Their attribution is displayed on the map
as their licences require.

The map is built with [Leaflet](https://leafletjs.com/) 1.9.4 (BSD-2-Clause),
vendored into the repository and embedded in the binary — there is no CDN
dependency. See `internal/web/assets/static/vendor/leaflet/VERSION` for the
version, licence and checksums.

If the tile provider is unreachable, the route, the markers and every control
stay usable over a blank backdrop, and the statistics are unaffected. With
JavaScript disabled the map is replaced by a short note; everything else on the
page still renders.

## Privacy

- Your GPX file is processed **in memory** and never written to disk.
- The **server makes no outbound network connections at all**. It does not
  proxy, relay or cache map tiles.
- The `elevation` command is the one exception, and it runs only when you call
  it. It sends your track's **coordinates** (latitude and longitude, nothing
  else: no times, names or other content) to the DEM server, which is
  `api.opentopodata.org` unless you pass `--dem-url`. The provider therefore
  sees where your track goes. Point `--dem-url` at a self-hosted instance to
  keep the coordinates on your own machines. Computing statistics, in the CLI or
  in the web UI, never touches the network.
- Map background tiles are requested by **your browser**, directly from the tile
  provider. The provider therefore sees the geographic area you are looking at
  (as it would for any map on the web). It never receives your GPX file, your
  coordinates or your statistics.
- Nothing is stored client-side either: the selected layer, zoom and position
  are forgotten when you leave the page.

## Configuration

| Flag | Default | Applies to | Meaning |
|------|---------|-----------|---------|
| `--json` | off | stats | JSON output |
| `--charts` | off | stats | ASCII charts |
| `--no-color` | off | stats | never style the text output (see [Terminal styling](#terminal-styling)) |
| `--version` | off | stats | print version, commit, build date and Go toolchain, then exit (see [Version](#version)) |
| `--pause-speed` | 0.1 | stats, serve | stationary speed threshold (km/h); a segment at or below it counts as stopped |
| `--pause-duration` | 2m0s | stats, serve | minimum pause duration |
| `--elevation-noise` | 18.0 | stats, serve | elevation dead-band (m): rises and drops smaller than this are ignored in ascent and descent |
| `--max-points` | 500000 | all | maximum track points accepted |
| `--addr` | `:8080` | serve | listen address |
| `--max-upload` | 26214400 (25 MB) | serve | maximum upload size (bytes) |
| `-o` | stdout | elevation | write the enriched GPX to this file (never the input) |
| `-w` | off | elevation | write the enriched GPX back over the input (atomic, no backup) |
| `--dem-url` | `https://api.opentopodata.org/v1/eudem25m,srtm30m` | elevation | Open Topo Data dataset endpoint, public or self-hosted; a comma chains fallback datasets |
| `--replace` | off | elevation | take every elevation from the DEM, not only the missing ones |

In the web UI the two limits interact: a GPX file averages ~100 bytes per track
point, so `--max-upload` binds well before `--max-points`. At the defaults the
practical ceiling is around **260,000 points** (a ~26 MB file); larger uploads are
rejected with `413` before the point limit applies. Raise `--max-upload` too if
you need to analyse longer tracks in the browser. The CLI reads from disk and is
bounded only by `--max-points`.

## Development

```sh
go test -race ./...   # unit + handler tests with the race detector (or: task test)
task lint             # gofmt + go vet + golangci-lint
task demo             # re-record doc/demo.gif from doc/demo.tape (needs vhs, ttyd, ffmpeg)
```

## Project layout

- `cmd/gpx-stats` — thin entrypoint (CLI, `serve` and `elevation` dispatch)
- `internal/gpx` — hardened GPX parser (stdlib `encoding/xml`), plus the
  byte-offset splicer that writes `<ele>` without re-encoding the file
- `internal/stats` — pure statistics engine (distance, elevation, effort,
  pauses, splits)
- `internal/config` — typed configuration
- `internal/dem` — Open Topo Data client used by `elevation`; the only package
  that opens outbound connections, and never imported by `internal/web`
- `internal/cli` — text/JSON output and ASCII charts (`asciigraph`)
- `internal/web` — HTTP server, embedded templates/assets, SVG charts (`go-analyze/charts`)
- `testdata/` — sample and adversarial GPX fixtures

The domain packages (`gpx`, `stats`, `config`) never import the transport
packages (`cli`, `web`), so both interfaces compute identical results.
