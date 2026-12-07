package stats_test

import (
	"math"
	"testing"

	"github.com/sgaunet/gpx-stats/internal/gpx"
	"github.com/sgaunet/gpx-stats/internal/stats"
)

func elePts(elevations ...float64) []gpx.TrackPoint {
	pts := make([]gpx.TrackPoint, len(elevations))
	for i, e := range elevations {
		pts[i] = gpx.TrackPoint{HasEle: true, Ele: e}
	}
	return pts
}

// TestElevationChange pins the symmetric dead-band. Every profile is checked
// for gain and loss together, because both come from the same pass over the
// same shared baseline.
func TestElevationChange(t *testing.T) {
	tests := []struct {
		name     string
		pts      []gpx.TrackPoint
		noise    float64
		wantGain float64
		wantLoss float64
	}{
		{"sum of positive deltas, no noise", elePts(100, 105, 110, 112), 0, 12, 0},
		{"sum of negative deltas, no noise", elePts(112, 107, 102, 100), 0, 0, 12},
		{"noise filters small rises", elePts(100, 105, 110, 112), 3, 10, 0},
		{"noise filters small drops", elePts(112, 107, 102, 100), 3, 0, 10},
		{"descend then ascend", elePts(100, 90, 95), 0, 5, 10},
		{"ascend then descend", elePts(100, 110, 105), 0, 10, 5},
		{"flat", elePts(100, 100, 100), 0, 0, 0},
		{"steady small rising steps counted above threshold", elePts(100, 101, 102, 103, 104), 3, 3, 0},
		{"steady small falling steps counted above threshold", elePts(104, 103, 102, 101, 100), 3, 0, 3},
		{"pure climb has no descent", elePts(100, 110, 120), 3, 20, 0},
		{"points without elevation ignored", []gpx.TrackPoint{{}, {}}, 0, 0, 0},
		{"empty", nil, 3, 0, 0},
		{"single point", elePts(100), 3, 0, 0},

		// What the shared baseline changes. Two one-sided baselines, each
		// following every move in the opposite direction, counted these.
		{"jitter inside the band counts nothing", elePts(100, 99, 101, 98, 102, 100), 3, 0, 0},
		// One-sided baselines: 24 m of gain and 16 m of loss out of pure sawtooth.
		{"sawtooth inside the band counts nothing", elePts(100, 96, 104, 96, 104, 96, 104), 5, 0, 0},
		// One-sided baselines: 60 m of gain for a net 50 m climb, because each
		// dip restarted the count from a lower baseline.
		{"dips on a climb are not counted again", elePts(100, 120, 115, 135, 130, 150), 18, 50, 0},
		{"wobble at the summit is ignored", elePts(100, 150, 145, 150, 145, 150), 18, 50, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gain, loss := stats.ElevationChange(tt.pts, tt.noise)
			if math.Abs(gain-tt.wantGain) > 1e-6 {
				t.Errorf("gain = %g, want %g", gain, tt.wantGain)
			}
			if math.Abs(loss-tt.wantLoss) > 1e-6 {
				t.Errorf("loss = %g, want %g", loss, tt.wantLoss)
			}
			if gain < 0 || loss < 0 {
				t.Errorf("gain and loss must be positive, got %g and %g", gain, loss)
			}
		})
	}
}

// TestOutAndBackSymmetry pins FR-001b: on a track that returns to its starting
// elevation, the shared baseline makes gain and loss agree exactly.
func TestOutAndBackSymmetry(t *testing.T) {
	pts := elePts(100, 120, 140, 120, 100)

	gain, loss := stats.ElevationChange(pts, 3)

	if gain <= 0 {
		t.Fatalf("fixture should climb, got gain %g", gain)
	}
	if gain != loss {
		t.Errorf("out-and-back gain %g and loss %g should be equal", gain, loss)
	}
}
