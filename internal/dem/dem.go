// Package dem looks up terrain elevations from a digital elevation model (DEM)
// served by an Open Topo Data instance (https://www.opentopodata.org).
//
// It is the only package in gpx-stats that opens outbound network connections,
// and only the `elevation` CLI subcommand imports it. The web server must never
// depend on it, directly or transitively: `serve` makes no outbound calls, and
// internal/web's isolation test enforces that.
package dem

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/sgaunet/gpx-stats/internal/config"
)

const (
	// maxResponseBytes caps how much of a response body is read. A full batch
	// of 100 results is about 10 KB, so this is generous and still bounded.
	maxResponseBytes = 1 << 20
	// maxErrorRunes bounds how much of a server-supplied error is repeated.
	maxErrorRunes = 200
	// The plausible range of a terrain elevation in meters, with margin: the
	// Mariana Trench is about -10,994 m and Everest 8,849 m. A value outside it
	// means a broken or misconfigured server, not a real altitude.
	minElevation = -11000.0
	maxElevation = 9000.0
)

// Location is a WGS84 coordinate to look up.
type Location struct {
	Lat float64
	Lon float64
}

// Elevation is the DEM's answer for one location. OK is false when the DEM has
// no value there: outside the dataset's coverage, or a NODATA cell.
type Elevation struct {
	Meters float64
	OK     bool
}

// Client queries an Open Topo Data dataset endpoint. It sends locations in
// batches, paces its requests and retries transient failures, all as set by
// its config.DEM.
type Client struct {
	cfg  config.DEM
	http *http.Client
}

// New returns a Client for cfg. Every request is bounded by cfg.Timeout. The
// caller is expected to have validated cfg.
func New(cfg config.DEM) *Client {
	return &Client{cfg: cfg, http: &http.Client{Timeout: cfg.Timeout}}
}

// Lookup returns one Elevation per location, in the order given. Locations are
// sent in batches of at most cfg.BatchSize. The starts of two consecutive
// requests, retries included, are at least cfg.Interval apart. progress, when
// non-nil, is called after each completed batch with the number of batches
// done and the total.
//
// Lookup is all-or-nothing: if any batch fails after its retries, it returns an
// error and no elevations.
func (c *Client) Lookup(ctx context.Context, locs []Location, progress func(done, total int)) ([]Elevation, error) {
	size := c.cfg.BatchSize
	total := (len(locs) + size - 1) / size
	out := make([]Elevation, 0, len(locs))
	var last time.Time // start of the previous request; zero before the first
	for i := range total {
		batch := locs[i*size : min((i+1)*size, len(locs))]
		elev, err := c.fetch(ctx, batch, &last)
		if err != nil {
			return nil, fmt.Errorf("DEM request %d/%d: %w", i+1, total, err)
		}
		out = append(out, elev...)
		if progress != nil {
			progress(i+1, total)
		}
	}
	return out, nil
}

// fetch sends one batch, retrying transient failures. last is the start time of
// the previous request and is updated on every attempt.
func (c *Client) fetch(ctx context.Context, batch []Location, last *time.Time) ([]Elevation, error) {
	body, err := requestBody(batch)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for attempt := 1; attempt <= c.cfg.MaxAttempts; attempt++ {
		delay := time.Duration(0)
		if !last.IsZero() {
			delay = c.cfg.Interval - time.Since(*last)
		}
		if attempt > 1 {
			delay = max(delay, c.cfg.Backoff<<(attempt-2))
		}
		if err := sleep(ctx, delay); err != nil {
			return nil, err
		}
		*last = time.Now()

		elev, retry, err := c.do(ctx, body, len(batch))
		if err == nil {
			return elev, nil
		}
		if !retry || ctx.Err() != nil {
			return nil, err
		}
		lastErr = err
	}
	return nil, fmt.Errorf("giving up after %d attempts: %w", c.cfg.MaxAttempts, lastErr)
}

// do performs a single request. retry reports whether the failure is transient:
// a transport error or timeout, 429 Too Many Requests, or a 5xx.
func (c *Client) do(ctx context.Context, body []byte, n int) (elev []Elevation, retry bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL, bytes.NewReader(body))
	if err != nil {
		return nil, false, fmt.Errorf("building request for %s: %w", c.cfg.URL, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "gpx-stats")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, true, fmt.Errorf("contacting the DEM server: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, true, fmt.Errorf("reading the DEM response: %w", err)
	}
	if len(data) > maxResponseBytes {
		return nil, false, fmt.Errorf("DEM response exceeds %d bytes; check --dem-url", maxResponseBytes)
	}

	var r response
	decodeErr := json.Unmarshal(data, &r)

	if resp.StatusCode != http.StatusOK {
		transient := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		msg := "DEM server answered " + resp.Status
		if decodeErr == nil && r.Error != "" {
			msg += ": " + sanitize(r.Error)
		}
		if !transient {
			msg += "; check --dem-url"
		}
		return nil, transient, errors.New(msg)
	}
	if decodeErr != nil {
		return nil, false, fmt.Errorf("DEM response is not valid JSON (check --dem-url): %w", decodeErr)
	}
	if r.Status != "OK" {
		msg := fmt.Sprintf("DEM server reported status %q", sanitize(r.Status))
		if r.Error != "" {
			msg += ": " + sanitize(r.Error)
		}
		return nil, false, errors.New(msg)
	}
	if len(r.Results) != n {
		return nil, false, fmt.Errorf("DEM server returned %d results for %d locations", len(r.Results), n)
	}

	elev = make([]Elevation, n)
	for i, res := range r.Results {
		if res.Elevation == nil {
			continue // outside coverage or NODATA: OK stays false
		}
		v := *res.Elevation
		if math.IsNaN(v) || math.IsInf(v, 0) || v < minElevation || v > maxElevation {
			return nil, false, fmt.Errorf("DEM server returned an implausible elevation %g m", v)
		}
		elev[i] = Elevation{Meters: v, OK: true}
	}
	return elev, false, nil
}

// response mirrors the Open Topo Data JSON answer. Results are in the same
// order as the requested locations; elevation is null where the dataset has no
// value.
type response struct {
	Status  string `json:"status"`
	Error   string `json:"error"`
	Results []struct {
		Elevation *float64 `json:"elevation"`
	} `json:"results"`
}

// requestBody encodes a batch as Open Topo Data's POST body: one string of
// "lat,lon" pairs joined by "|". The dataset's own defaults apply for
// interpolation and NODATA (bilinear, null).
func requestBody(batch []Location) ([]byte, error) {
	pairs := make([]string, len(batch))
	for i, l := range batch {
		pairs[i] = strconv.FormatFloat(l.Lat, 'f', -1, 64) + "," + strconv.FormatFloat(l.Lon, 'f', -1, 64)
	}
	body, err := json.Marshal(struct {
		Locations string `json:"locations"`
	}{strings.Join(pairs, "|")})
	if err != nil {
		return nil, fmt.Errorf("encoding DEM request: %w", err)
	}
	return body, nil
}

// sleep waits for d, or returns early with the context's error.
func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// sanitize makes a server-supplied string safe to print on a terminal: control
// characters (escape sequences included) become spaces and the length is
// bounded.
func sanitize(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > maxErrorRunes {
		s = string(r[:maxErrorRunes]) + "…"
	}
	return s
}
