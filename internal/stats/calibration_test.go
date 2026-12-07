package stats_test

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/sgaunet/gpx-stats/internal/config"
	"github.com/sgaunet/gpx-stats/internal/gpx"
	"github.com/sgaunet/gpx-stats/internal/stats"
)

// TestDefaultElevationMatchesIPhiGeNie pins the calibration behind
// config.DefaultElevationNoiseMeters: with no flag, ascent and descent must
// land near what iPhiGéNie (tracks.iphigen.ie) reports for the same routes.
//
// The fixtures are HRP stages planned in Whympr, which exports no elevation;
// their <ele> values were sampled from EU-DEM 25 m (Open Topo Data) at ~14 m
// point spacing. Adding a reference stage is one more row.
func TestDefaultElevationMatchesIPhiGeNie(t *testing.T) {
	const tolerance = 0.05

	tests := []struct {
		file             string
		wantAsc, wantDsc float64 // iPhiGéNie, in meters
	}{
		{"hrp_j01.gpx", 823, 604},  // Hendaye → Col de Lizuniaga
		{"hrp_j02.gpx", 991, 1022}, // Col de Lizuniaga → Elizondo
		{"hrp_j03.gpx", 756, 578},  // Elizondo → Les Aldudes
	}
	cfg := config.Default()
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			f, err := os.Open(filepath.Join("..", "..", "testdata", tt.file))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = f.Close() }()

			track, err := gpx.Parse(f, cfg.MaxUploadBytes, cfg.MaxTrackPoints)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			res := stats.Compute(track, cfg)
			if !res.HasElevation {
				t.Fatalf("fixture should carry elevation on every point")
			}
			for _, c := range []struct {
				name      string
				got, want float64
			}{
				{"ascent", res.AscendingElevationM, tt.wantAsc},
				{"descent", res.DescendingElevationM, tt.wantDsc},
			} {
				if dev := math.Abs(c.got-c.want) / c.want; dev > tolerance {
					t.Errorf("%s = %.0f m, iPhiGéNie %.0f m: %.1f %% off, want within %.0f %%",
						c.name, c.got, c.want, 100*dev, 100*tolerance)
				}
			}
		})
	}
}
