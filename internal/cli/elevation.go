package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"time"

	"github.com/sgaunet/gpx-stats/internal/config"
	"github.com/sgaunet/gpx-stats/internal/dem"
	"github.com/sgaunet/gpx-stats/internal/gpx"
)

// publicDEMHost is the free public Open Topo Data API, whose published limit is
// 1000 requests per day.
const (
	publicDEMHost       = "api.opentopodata.org"
	publicDEMDailyLimit = 1000
)

// runElevation implements `gpx-stats elevation [flags] <in.gpx>`: it fills
// track-point elevations from a digital elevation model and writes the enriched
// GPX to stdout or to -o.
//
// This is the only subcommand that makes network calls. It sends the track's
// coordinates, and nothing else from the file, to the DEM server.
func runElevation(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gpx-stats elevation", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: gpx-stats elevation [flags] <in.gpx>")
		fmt.Fprintln(stderr, "\nFills missing track-point elevations from a digital elevation model (Open Topo Data)")
		fmt.Fprintln(stderr, "and writes the enriched GPX to stdout. The track's coordinates are sent to the DEM server.")
		fmt.Fprintln(stderr, "\nflags:")
		fs.PrintDefaults()
	}

	outPath := fs.String("o", "", "write the enriched GPX to this file instead of stdout (overwritten if it exists; never the input)")
	demURL := fs.String("dem-url", config.DefaultDEMURL,
		"Open Topo Data dataset endpoint: the public API or a self-hosted instance")
	replace := fs.Bool("replace", false,
		"take every track point's elevation from the DEM, not only the missing ones")
	maxPoints := fs.Int("max-points", config.DefaultMaxTrackPoints, "maximum track points accepted")

	if code, done := parseFlags(fs, args, stderr); done {
		return code
	}
	rest := fs.Args()
	if len(rest) != 1 {
		fs.Usage()
		return exitUsage
	}
	inPath := rest[0]

	cfg := config.Default()
	cfg.MaxTrackPoints = *maxPoints
	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(stderr, "error: invalid configuration: %v\n", err)
		return exitUsage
	}
	demCfg := config.DefaultDEM()
	demCfg.URL = *demURL
	if err := demCfg.Validate(); err != nil {
		fmt.Fprintf(stderr, "error: invalid --dem-url: %v\n", err)
		return exitUsage
	}

	// Checked before anything is read or sent: the input is never modified in
	// place, whatever path, symlink or hard link names it.
	if *outPath != "" && sameFile(inPath, *outPath) {
		fmt.Fprintf(stderr, "error: refusing to write over the input file %s: the input is never modified in place; "+
			"choose another -o path\n", inPath)
		return exitUsage
	}

	doc, code := openDocument(inPath, cfg, stderr)
	if doc == nil {
		return code
	}
	points := doc.Track.Points

	// targets are the indices, in Track.Points, of the points to look up.
	var targets []int
	for i, p := range points {
		if *replace || !p.HasEle {
			targets = append(targets, i)
		}
	}
	if len(targets) == 0 {
		if err := writeOutput(doc, nil, *outPath, stdout); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return exitRuntime
		}
		if len(points) == 0 {
			fmt.Fprintln(stderr, "note: the file has no track points (<trkpt>) to fill; waypoints and route "+
				"points are not filled. The output is the input, unchanged.")
		} else {
			fmt.Fprintln(stderr, "note: every track point already has an elevation; the output is the input, "+
				"unchanged. Use --replace to take every elevation from the DEM.")
		}
		return exitOK
	}

	host := demHost(demCfg.URL)
	requests := (len(targets) + demCfg.BatchSize - 1) / demCfg.BatchSize
	fmt.Fprintf(stderr, "querying %s for %d track points in %d requests (about %s)\n",
		host, len(targets), requests, (time.Duration(requests) * demCfg.Interval).Round(time.Second))
	if host == publicDEMHost && requests > publicDEMDailyLimit {
		fmt.Fprintf(stderr, "warning: %d requests exceed the public API's limit of %d per day; split the file "+
			"or use a self-hosted instance with --dem-url\n", requests, publicDEMDailyLimit)
	}

	locs := make([]dem.Location, len(targets))
	for j, i := range targets {
		locs[j] = dem.Location{Lat: points[i].Lat, Lon: points[i].Lon}
	}
	var progress func(done, total int)
	if isTerminal(stderr) {
		progress = func(done, total int) {
			fmt.Fprintf(stderr, "\r  request %d/%d", done, total)
			if done == total {
				fmt.Fprintln(stderr)
			}
		}
	}
	elevations, err := dem.New(demCfg).Lookup(context.Background(), locs, progress)
	if err != nil {
		if progress != nil {
			fmt.Fprintln(stderr)
		}
		fmt.Fprintf(stderr, "error: %v (nothing was written)\n", err)
		return exitRuntime
	}

	values := make(map[int]float64, len(targets))
	for j, i := range targets {
		if elevations[j].OK {
			values[i] = elevations[j].Meters
		}
	}
	if err := writeOutput(doc, values, *outPath, stdout); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return exitRuntime
	}
	reportFill(stderr, points, targets, values, host, *replace)
	return exitOK
}

// openDocument opens and parses the input. A nil Document means the caller
// should return code; the error has already been reported.
func openDocument(path string, cfg config.Config, stderr io.Writer) (*gpx.Document, int) {
	f, err := os.Open(path)
	if err != nil {
		fmt.Fprintf(stderr, "error: cannot open %s: %v\n", path, err)
		return nil, exitRuntime
	}
	defer func() { _ = f.Close() }()
	doc, err := gpx.ParseDocument(f, cfg.MaxUploadBytes, cfg.MaxTrackPoints)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return nil, exitRuntime
	}
	return doc, exitOK
}

// writeOutput writes the document with values applied to path, or to stdout
// when path is empty. It runs only once every lookup has succeeded, so a failed
// run never leaves a partial file behind.
func writeOutput(doc *gpx.Document, values map[int]float64, path string, stdout io.Writer) error {
	data, err := doc.WithElevations(values)
	if err != nil {
		return fmt.Errorf("writing elevations: %w", err)
	}
	if path == "" {
		if _, err := stdout.Write(data); err != nil {
			return fmt.Errorf("writing output: %w", err)
		}
		return nil
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("cannot write %s: %w", path, err)
	}
	return nil
}

// reportFill summarises the run on stderr: how many points were filled, which
// had no DEM value, and whether the output mixes recorded and DEM elevations.
func reportFill(w io.Writer, points []gpx.TrackPoint, targets []int, values map[int]float64,
	host string, replace bool) {
	fmt.Fprintf(w, "filled %d of %d track points from %s\n", len(values), len(targets), host)

	if gaps := len(targets) - len(values); gaps > 0 {
		fmt.Fprintf(w, "note: the DEM has no value for %d track points (outside its coverage); they were left "+
			"unchanged. Another dataset may cover them (--dem-url)\n", gaps)
	}
	missing, recorded := 0, 0
	for i, p := range points {
		_, filled := values[i]
		switch {
		case filled:
		case p.HasEle:
			recorded++
		default:
			missing++
		}
	}
	if missing > 0 && len(points) >= 2 {
		fmt.Fprintf(w, "note: %d track points still have no <ele>, so gpx-stats will report elevation as "+
			"unavailable for this track\n", missing)
	}
	if recorded > 0 && len(values) > 0 {
		msg := fmt.Sprintf("warning: %d track points keep their recorded elevation and %d come from the DEM; "+
			"the two sources can disagree, leaving steps where they meet", recorded, len(values))
		if !replace {
			msg += ". Use --replace to take every elevation from the DEM"
		}
		fmt.Fprintln(w, msg)
	}
}

// sameFile reports whether a and b name the same existing file. A path that
// cannot be read is not the same file: the open that follows reports why.
func sameFile(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(ai, bi)
}

// demHost names the DEM server in messages: its host, never the full URL, which
// may carry credentials of a self-hosted instance.
func demHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "the DEM server"
	}
	return u.Host
}
