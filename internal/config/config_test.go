package config_test

import (
	"testing"
	"time"

	"github.com/sgaunet/gpx-stats/internal/config"
)

func TestDefaultIsValid(t *testing.T) {
	if err := config.Default().Validate(); err != nil {
		t.Fatalf("Default() should be valid, got: %v", err)
	}
	d := config.Default()
	if d.StationarySpeedKmh != 0.1 {
		t.Errorf("default stationary speed = %g, want 0.1", d.StationarySpeedKmh)
	}
	if d.MinPauseDuration != 120*time.Second {
		t.Errorf("default min pause = %s, want 2m0s", d.MinPauseDuration)
	}
	if d.ElevationNoiseMeters != 18.0 {
		t.Errorf("default elevation noise = %g, want 18.0", d.ElevationNoiseMeters)
	}
	if d.MaxUploadBytes != 25<<20 {
		t.Errorf("default max upload = %d, want %d", d.MaxUploadBytes, 25<<20)
	}
	if d.MaxTrackPoints != 500_000 {
		t.Errorf("default max points = %d, want 500000", d.MaxTrackPoints)
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(c *config.Config)
		wantErr bool
	}{
		{"default", func(*config.Config) {}, false},
		{"zero stationary speed allowed", func(c *config.Config) { c.StationarySpeedKmh = 0 }, false},
		{"negative stationary speed", func(c *config.Config) { c.StationarySpeedKmh = -1 }, true},
		{"zero pause duration", func(c *config.Config) { c.MinPauseDuration = 0 }, true},
		{"negative pause duration", func(c *config.Config) { c.MinPauseDuration = -5 }, true},
		{"negative elevation noise", func(c *config.Config) { c.ElevationNoiseMeters = -0.1 }, true},
		{"zero max upload", func(c *config.Config) { c.MaxUploadBytes = 0 }, true},
		{"negative max points", func(c *config.Config) { c.MaxTrackPoints = -10 }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := config.Default()
			tt.mutate(&c)
			err := c.Validate()
			if tt.wantErr && err == nil {
				t.Fatalf("expected error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestDefaultDEMIsValid(t *testing.T) {
	d := config.DefaultDEM()
	if err := d.Validate(); err != nil {
		t.Fatalf("DefaultDEM() should be valid, got: %v", err)
	}
	if d.URL != "https://api.opentopodata.org/v1/eudem25m,srtm30m" {
		t.Errorf("default DEM URL = %q, want public EU-DEM with the SRTM fallback", d.URL)
	}
	// The public API's published limits: 100 locations per request, 1 call/s.
	if d.BatchSize != 100 {
		t.Errorf("default batch size = %d, want 100", d.BatchSize)
	}
	if d.Interval != time.Second {
		t.Errorf("default interval = %s, want 1s", d.Interval)
	}
	if d.Timeout <= 0 || d.MaxAttempts < 2 {
		t.Errorf("default DEM must time out and retry, got timeout %s, attempts %d", d.Timeout, d.MaxAttempts)
	}
}

func TestDEMValidate(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(d *config.DEM)
		wantErr bool
	}{
		{"default", func(*config.DEM) {}, false},
		{"self-hosted http", func(d *config.DEM) { d.URL = "http://localhost:5000/v1/eudem25m" }, false},
		{"zero interval allowed", func(d *config.DEM) { d.Interval = 0 }, false},
		{"zero backoff allowed", func(d *config.DEM) { d.Backoff = 0 }, false},
		{"empty url", func(d *config.DEM) { d.URL = "" }, true},
		{"ftp scheme", func(d *config.DEM) { d.URL = "ftp://example.com/v1/eudem25m" }, true},
		{"no host", func(d *config.DEM) { d.URL = "https:///v1/eudem25m" }, true},
		{"relative url", func(d *config.DEM) { d.URL = "/v1/eudem25m" }, true},
		{"unparsable url", func(d *config.DEM) { d.URL = "http://[::1" }, true},
		{"zero batch", func(d *config.DEM) { d.BatchSize = 0 }, true},
		{"negative interval", func(d *config.DEM) { d.Interval = -time.Second }, true},
		{"zero timeout", func(d *config.DEM) { d.Timeout = 0 }, true},
		{"negative backoff", func(d *config.DEM) { d.Backoff = -time.Second }, true},
		{"zero attempts", func(d *config.DEM) { d.MaxAttempts = 0 }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := config.DefaultDEM()
			tt.mutate(&d)
			err := d.Validate()
			if tt.wantErr && err == nil {
				t.Fatalf("expected error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
