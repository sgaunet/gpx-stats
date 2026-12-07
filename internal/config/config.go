// Package config holds the typed, centralized configuration for gpx-stats.
//
// Configuration is explicit and passed to the statistics engine and transports
// rather than read from package-level globals (project constitution: explicit,
// typed configuration).
package config

import (
	"fmt"
	"net/url"
	"time"
)

// Default values for configuration fields.
const (
	// DefaultStationarySpeedKmh is deliberately small: it tolerates the GPS
	// jitter a stopped device still records, without counting slow movement as
	// a stop. Set it to 0 to require a true standstill.
	DefaultStationarySpeedKmh = 0.1
	DefaultMinPauseDuration   = 120 * time.Second
	// DefaultElevationNoiseMeters is calibrated, not guessed: at 18 m the
	// ascent and descent of HRP stages J1–J3 (testdata/hrp_j0*.gpx) land within
	// ±5 % of what iPhiGéNie reports for the same routes.
	DefaultElevationNoiseMeters = 18.0
	DefaultMaxUploadBytes       = int64(25 << 20) // 25 MiB
	DefaultMaxTrackPoints       = 500_000
	DefaultServerAddr           = ":8080"
)

// Config carries every tunable parameter for computing statistics and running
// the web server. Construct with Default and override fields as needed, then
// call Validate before use.
type Config struct {
	// StationarySpeedKmh is the speed at or below which a segment is considered
	// stationary for pause detection. Zero requires a true standstill.
	StationarySpeedKmh float64
	// MinPauseDuration is the minimum length of a stationary run to count as a
	// pause.
	MinPauseDuration time.Duration
	// ElevationNoiseMeters is the half-width of the symmetric dead-band that
	// filters elevation noise out of both ascent and descent: rises and drops
	// smaller than this are ignored.
	ElevationNoiseMeters float64
	// MaxUploadBytes bounds the size of a GPX input (defense against memory
	// exhaustion).
	MaxUploadBytes int64
	// MaxTrackPoints bounds the number of track points accepted from an input.
	MaxTrackPoints int
	// ServerAddr is the listen address used by the web server.
	ServerAddr string
}

// Default returns a Config populated with the documented default values.
func Default() Config {
	return Config{
		StationarySpeedKmh:   DefaultStationarySpeedKmh,
		MinPauseDuration:     DefaultMinPauseDuration,
		ElevationNoiseMeters: DefaultElevationNoiseMeters,
		MaxUploadBytes:       DefaultMaxUploadBytes,
		MaxTrackPoints:       DefaultMaxTrackPoints,
		ServerAddr:           DefaultServerAddr,
	}
}

// Validate reports the first invalid field, if any, with an actionable message.
func (c Config) Validate() error {
	if c.StationarySpeedKmh < 0 {
		return fmt.Errorf("stationary speed must be >= 0 km/h, got %g", c.StationarySpeedKmh)
	}
	if c.MinPauseDuration <= 0 {
		return fmt.Errorf("minimum pause duration must be > 0, got %s", c.MinPauseDuration)
	}
	if c.ElevationNoiseMeters < 0 {
		return fmt.Errorf("elevation noise threshold must be >= 0 m, got %g", c.ElevationNoiseMeters)
	}
	if c.MaxUploadBytes <= 0 {
		return fmt.Errorf("max upload bytes must be > 0, got %d", c.MaxUploadBytes)
	}
	if c.MaxTrackPoints <= 0 {
		return fmt.Errorf("max track points must be > 0, got %d", c.MaxTrackPoints)
	}
	return nil
}

// Default values for the digital elevation model (DEM) client used by the
// `elevation` subcommand. They follow the published limits of the public Open
// Topo Data API: at most 100 locations per request and one request per second.
//
// DefaultDEMURL chains two datasets: Open Topo Data answers from EU-DEM 25 m and
// falls back to SRTM 30 m only where EU-DEM has no value, within the same
// request. EU-DEM masks the sea, so without the fallback a route starting on a
// beach (HRP stage 1 at Hendaye) keeps points with no elevation, and gpx-stats
// still reports the whole track's elevation as unavailable.
const (
	DefaultDEMURL         = "https://api.opentopodata.org/v1/eudem25m,srtm30m"
	DefaultDEMBatchSize   = 100
	DefaultDEMInterval    = time.Second
	DefaultDEMTimeout     = 30 * time.Second
	DefaultDEMMaxAttempts = 4
	DefaultDEMBackoff     = 2 * time.Second
)

// DEM configures the elevation lookup client. It is deliberately separate from
// Config: only the `elevation` subcommand talks to the network, and `serve`
// must neither carry nor validate a setting it never uses.
type DEM struct {
	// URL is the Open Topo Data dataset endpoint, e.g. the public eudem25m
	// dataset or a self-hosted instance.
	URL string
	// BatchSize is the maximum number of locations sent in one request.
	BatchSize int
	// Interval is the minimum time between the starts of two requests,
	// retries included.
	Interval time.Duration
	// Timeout bounds every single request.
	Timeout time.Duration
	// Backoff is the base delay before a retry; it doubles on each attempt.
	Backoff time.Duration
	// MaxAttempts is the number of tries per request, the first one included.
	MaxAttempts int
}

// DefaultDEM returns a DEM populated with the documented default values.
func DefaultDEM() DEM {
	return DEM{
		URL:         DefaultDEMURL,
		BatchSize:   DefaultDEMBatchSize,
		Interval:    DefaultDEMInterval,
		Timeout:     DefaultDEMTimeout,
		Backoff:     DefaultDEMBackoff,
		MaxAttempts: DefaultDEMMaxAttempts,
	}
}

// Validate reports the first invalid field, if any, with an actionable message.
func (d DEM) Validate() error {
	u, err := url.Parse(d.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("DEM URL must be an absolute http or https URL such as %s, got %q",
			DefaultDEMURL, d.URL)
	}
	if d.BatchSize <= 0 {
		return fmt.Errorf("DEM batch size must be > 0, got %d", d.BatchSize)
	}
	if d.Interval < 0 {
		return fmt.Errorf("DEM request interval must be >= 0, got %s", d.Interval)
	}
	if d.Timeout <= 0 {
		return fmt.Errorf("DEM request timeout must be > 0, got %s", d.Timeout)
	}
	if d.Backoff < 0 {
		return fmt.Errorf("DEM retry backoff must be >= 0, got %s", d.Backoff)
	}
	if d.MaxAttempts < 1 {
		return fmt.Errorf("DEM max attempts must be >= 1, got %d", d.MaxAttempts)
	}
	return nil
}
