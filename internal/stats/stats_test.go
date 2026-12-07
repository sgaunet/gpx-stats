package stats_test

import (
	"math"
	"testing"
	"time"

	"github.com/sgaunet/gpx-stats/internal/config"
	"github.com/sgaunet/gpx-stats/internal/gpx"
	"github.com/sgaunet/gpx-stats/internal/stats"
)

func computeBase() time.Time { return time.Date(2023, 6, 15, 8, 0, 0, 0, time.UTC) }

// fullTrack mirrors testdata/sample.gpx: eight points with a 70s pause.
func fullTrack() gpx.Track {
	base := computeBase()
	mk := func(lon, ele float64, sec int) gpx.TrackPoint {
		return gpx.TrackPoint{
			Lat: 45, Lon: lon, Ele: ele, HasEle: true,
			HasTime: true, Time: base.Add(time.Duration(sec) * time.Second),
		}
	}
	return gpx.Track{
		HasElevation: true, HasTimes: true,
		Points: []gpx.TrackPoint{
			mk(6.0000, 100, 0),
			mk(6.0004, 105, 10),
			mk(6.0008, 110, 20),
			mk(6.0012, 112, 30),
			mk(6.0012, 112, 40),
			mk(6.0012, 112, 100),
			mk(6.0016, 118, 110),
			mk(6.0020, 125, 120),
		},
	}
}

// pauseAwareConfig lowers the minimum pause duration so the 70s standstill in
// fullTrack is detected. The default 2m minimum deliberately ignores it; this
// config keeps the pause arithmetic under test regardless of that default.
func pauseAwareConfig() config.Config {
	cfg := config.Default()
	cfg.MinPauseDuration = 10 * time.Second
	return cfg
}

func TestComputeFull(t *testing.T) {
	res := stats.Compute(fullTrack(), pauseAwareConfig())

	if res.PointCount != 8 {
		t.Errorf("PointCount = %d, want 8", res.PointCount)
	}
	if res.TotalTime != 120*time.Second {
		t.Errorf("TotalTime = %s, want 120s", res.TotalTime)
	}
	if res.PauseCount != 1 {
		t.Errorf("PauseCount = %d, want 1", res.PauseCount)
	}
	if res.PauseTime != 70*time.Second {
		t.Errorf("PauseTime = %s, want 70s", res.PauseTime)
	}
	if res.MovingTime != 50*time.Second {
		t.Errorf("MovingTime = %s, want 50s", res.MovingTime)
	}
	// Core invariant.
	if res.MovingTime+res.PauseTime != res.TotalTime {
		t.Errorf("invariant broken: moving %s + pause %s != total %s",
			res.MovingTime, res.PauseTime, res.TotalTime)
	}
	if !res.HasElevation || res.AscendingElevationM <= 0 {
		t.Errorf("expected positive ascending elevation, got %g", res.AscendingElevationM)
	}
	if res.TotalDistanceKm <= 0 {
		t.Errorf("expected positive distance, got %g", res.TotalDistanceKm)
	}
	if res.AvgMovingSpeedKmh <= res.AvgSpeedKmh {
		t.Errorf("moving speed (%g) should exceed overall speed (%g)",
			res.AvgMovingSpeedKmh, res.AvgSpeedKmh)
	}
	if len(res.Splits) == 0 {
		t.Errorf("expected at least one split")
	}
}

func TestComputeNoTimes(t *testing.T) {
	track := gpx.Track{
		HasElevation: true, HasTimes: false,
		Points: []gpx.TrackPoint{
			{Lat: 45, Lon: 6.0000, Ele: 100, HasEle: true},
			// 30 m: clear of the default elevation dead-band.
			{Lat: 45, Lon: 6.0010, Ele: 130, HasEle: true},
		},
	}
	res := stats.Compute(track, config.Default())
	if res.HasTimes {
		t.Errorf("HasTimes should be false")
	}
	if res.TotalTime != 0 || res.MovingTime != 0 || res.PauseTime != 0 {
		t.Errorf("time metrics should be zero when timestamps are absent")
	}
	if len(res.Splits) != 0 {
		t.Errorf("no splits expected without timestamps")
	}
	if res.TotalDistanceKm <= 0 {
		t.Errorf("distance should still be computed, got %g", res.TotalDistanceKm)
	}
	if !res.HasElevation || res.AscendingElevationM <= 0 {
		t.Errorf("elevation should still be computed")
	}
	// FR-014: effort does not depend on timestamps, so it must be reported for
	// a track that carries elevation but no times.
	if res.EffortKmClimb <= 0 || res.EffortKmClimbDescent <= 0 {
		t.Errorf("effort should be computed without timestamps, got %g and %g",
			res.EffortKmClimb, res.EffortKmClimbDescent)
	}
}

// hillTrack climbs then descends, so both D+ and D- are non-zero.
func hillTrack() gpx.Track {
	mk := func(lon, ele float64) gpx.TrackPoint {
		return gpx.TrackPoint{Lat: 45, Lon: lon, Ele: ele, HasEle: true}
	}
	return gpx.Track{
		HasElevation: true,
		Points: []gpx.TrackPoint{
			mk(6.0000, 100), mk(6.0010, 150), mk(6.0020, 200),
			mk(6.0030, 150), mk(6.0040, 120),
		},
	}
}

func TestComputeEffort(t *testing.T) {
	res := stats.Compute(hillTrack(), config.Default())

	if !res.HasElevation {
		t.Fatalf("fixture should carry elevation")
	}
	if res.AscendingElevationM <= 0 || res.DescendingElevationM <= 0 {
		t.Fatalf("expected both gain and loss, got D+ %g and D- %g",
			res.AscendingElevationM, res.DescendingElevationM)
	}

	// FR-002 / FR-004: built from the same figures that are reported.
	wantClimb := res.TotalDistanceKm + res.AscendingElevationM/100
	if math.Abs(res.EffortKmClimb-wantClimb) > 1e-9 {
		t.Errorf("EffortKmClimb = %g, want %g", res.EffortKmClimb, wantClimb)
	}

	// FR-003 and data-model invariant 3.
	wantBoth := wantClimb + res.DescendingElevationM/300
	if math.Abs(res.EffortKmClimbDescent-wantBoth) > 1e-9 {
		t.Errorf("EffortKmClimbDescent = %g, want %g", res.EffortKmClimbDescent, wantBoth)
	}
	if res.EffortKmClimbDescent <= res.EffortKmClimb {
		t.Errorf("descent must add effort: %g not above %g",
			res.EffortKmClimbDescent, res.EffortKmClimb)
	}
}

// FR-010: without elevation the three fields stay zero so callers render them
// as unavailable rather than as a real zero.
func TestComputeNoElevationLeavesEffortZero(t *testing.T) {
	track := gpx.Track{
		Points: []gpx.TrackPoint{
			{Lat: 45, Lon: 6.0000},
			{Lat: 45, Lon: 6.0010},
		},
	}
	res := stats.Compute(track, config.Default())

	if res.HasElevation {
		t.Fatalf("fixture should not carry elevation")
	}
	if res.DescendingElevationM != 0 || res.EffortKmClimb != 0 || res.EffortKmClimbDescent != 0 {
		t.Errorf("effort fields must stay zero without elevation, got %g, %g, %g",
			res.DescendingElevationM, res.EffortKmClimb, res.EffortKmClimbDescent)
	}
	if res.TotalDistanceKm <= 0 {
		t.Errorf("distance should still be computed, got %g", res.TotalDistanceKm)
	}
}

// TestComputeEffortRates pins the four effort-per-hour figures against the
// numbers they are derived from, so a reader can reproduce them from what is on
// screen — the same guarantee the effort totals already carry.
func TestComputeEffortRates(t *testing.T) {
	res := stats.Compute(fullTrack(), pauseAwareConfig())

	if !res.HasElevation || !res.HasTimes {
		t.Fatalf("fixture should carry both elevation and timestamps")
	}
	if res.MovingTime >= res.TotalTime {
		t.Fatalf("fixture should contain a pause, got moving %s of total %s",
			res.MovingTime, res.TotalTime)
	}

	for _, tt := range []struct {
		name string
		got  float64
		want float64
	}{
		{"EffortSpeedKmhClimb", res.EffortSpeedKmhClimb, res.EffortKmClimb / res.TotalTime.Hours()},
		{"EffortSpeedKmhClimbDescent", res.EffortSpeedKmhClimbDescent,
			res.EffortKmClimbDescent / res.TotalTime.Hours()},
		{"EffortMovingSpeedKmhClimb", res.EffortMovingSpeedKmhClimb,
			res.EffortKmClimb / res.MovingTime.Hours()},
		{"EffortMovingSpeedKmhClimbDescent", res.EffortMovingSpeedKmhClimbDescent,
			res.EffortKmClimbDescent / res.MovingTime.Hours()},
	} {
		if math.Abs(tt.got-tt.want) > 1e-9 {
			t.Errorf("%s = %g, want %g", tt.name, tt.got, tt.want)
		}
	}

	// A pause shortens the divisor, so the moving rate is always the faster of
	// the pair — the same relation AvgMovingSpeedKmh has to AvgSpeedKmh.
	if res.EffortMovingSpeedKmhClimb <= res.EffortSpeedKmhClimb {
		t.Errorf("moving rate %g should exceed elapsed rate %g when the track pauses",
			res.EffortMovingSpeedKmhClimb, res.EffortSpeedKmhClimb)
	}
	// Every effort rate exceeds the plain speed it corresponds to: effort
	// kilometers are never fewer than the distance walked.
	if res.EffortSpeedKmhClimb <= res.AvgSpeedKmh {
		t.Errorf("effort rate %g should exceed plain avg speed %g",
			res.EffortSpeedKmhClimb, res.AvgSpeedKmh)
	}
}

// TestComputeEffortRatesNeedBothGates: the rates are the only metrics requiring
// elevation AND timestamps, so either one missing must leave all four at zero
// for callers to render as unavailable rather than as a real zero.
func TestComputeEffortRatesNeedBothGates(t *testing.T) {
	elevationNoTimes := gpx.Track{
		HasElevation: true, HasTimes: false,
		Points: []gpx.TrackPoint{
			{Lat: 45, Lon: 6.0000, Ele: 100, HasEle: true},
			{Lat: 45, Lon: 6.0010, Ele: 110, HasEle: true},
		},
	}
	base := computeBase()
	timesNoElevation := gpx.Track{
		HasElevation: false, HasTimes: true,
		Points: []gpx.TrackPoint{
			{Lat: 45, Lon: 6.0000, HasTime: true, Time: base},
			{Lat: 45, Lon: 6.0010, HasTime: true, Time: base.Add(time.Minute)},
		},
	}

	for _, tt := range []struct {
		name  string
		track gpx.Track
	}{
		{"elevation but no timestamps", elevationNoTimes},
		{"timestamps but no elevation", timesNoElevation},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res := stats.Compute(tt.track, config.Default())
			if res.EffortSpeedKmhClimb != 0 || res.EffortSpeedKmhClimbDescent != 0 ||
				res.EffortMovingSpeedKmhClimb != 0 || res.EffortMovingSpeedKmhClimbDescent != 0 {
				t.Errorf("effort rates must stay zero, got %g, %g, %g, %g",
					res.EffortSpeedKmhClimb, res.EffortSpeedKmhClimbDescent,
					res.EffortMovingSpeedKmhClimb, res.EffortMovingSpeedKmhClimbDescent)
			}
		})
	}
}

func TestComputeEmpty(t *testing.T) {
	res := stats.Compute(gpx.Track{}, config.Default())
	if res.PointCount != 0 || res.TotalDistanceKm != 0 {
		t.Errorf("empty track should yield zero values, got %+v", res)
	}
}

func TestComputeSinglePoint(t *testing.T) {
	track := gpx.Track{
		Points: []gpx.TrackPoint{{Lat: 45, Lon: 6, Ele: 100, HasEle: true}},
	}
	res := stats.Compute(track, config.Default())
	if res.PointCount != 1 {
		t.Errorf("PointCount = %d, want 1", res.PointCount)
	}
	if res.TotalDistanceKm != 0 {
		t.Errorf("single point distance = %g, want 0", res.TotalDistanceKm)
	}
}

// TestComputeDefaultsIgnoreShortPause documents the default thresholds: the 70s
// standstill in fullTrack is well under the stationary-speed threshold, but its
// duration falls under the 2m minimum, so it is not counted as a pause.
func TestComputeDefaultsIgnoreShortPause(t *testing.T) {
	res := stats.Compute(fullTrack(), config.Default())

	if res.PauseCount != 0 || res.PauseTime != 0 {
		t.Errorf("a 70s stop is below the 2m default minimum, got %d pauses (%s)",
			res.PauseCount, res.PauseTime)
	}
	if res.MovingTime != res.TotalTime {
		t.Errorf("with no pause, moving time %s should equal total time %s",
			res.MovingTime, res.TotalTime)
	}
	if res.AvgMovingSpeedKmh != res.AvgSpeedKmh {
		t.Errorf("with no pause, moving speed %g should equal overall speed %g",
			res.AvgMovingSpeedKmh, res.AvgSpeedKmh)
	}
}

func TestComputeMovingPlusPauseAlwaysEqualsTotal(t *testing.T) {
	res := stats.Compute(fullTrack(), config.Default())
	if d := res.TotalTime - (res.MovingTime + res.PauseTime); math.Abs(float64(d)) > 0 {
		t.Errorf("moving + pause must equal total, off by %s", d)
	}
}
