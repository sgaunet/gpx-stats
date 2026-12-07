package stats

import "github.com/sgaunet/gpx-stats/internal/gpx"

// elevationChange returns the cumulative elevation gain and loss in meters,
// both as positive quantities, in a single pass.
//
// It uses a symmetric dead-band: one baseline shared by both directions, and a
// band of ±noiseMeters around it. When elevation reaches baseline+noiseMeters
// the rise is counted as gain and the baseline moves up to it; when it reaches
// baseline-noiseMeters the drop is counted as loss and the baseline moves down
// to it. Anything inside the band changes nothing. noiseMeters == 0 makes it
// the plain sums of positive and negative deltas.
//
// Sharing the baseline is what filters noise in both directions at once. Two
// one-sided baselines — each following every move in the opposite direction —
// let a rise straight after a small dip count in full, so raising the threshold
// barely changed the result. Sharing it also makes the figures exactly
// symmetric: gain − loss is the net movement of the baseline, so a track that
// returns to its starting elevation reports gain equal to loss (within the
// band, for the final unclosed move).
//
// The default threshold is calibrated against the D+/D− iPhiGéNie reports for
// the same routes (see testdata/hrp_j0*.gpx and calibration_test.go).
//
// The baseline resets at every segment boundary: the elevation difference
// across an interrupted recording was not climbed or descended on this track,
// and counting it would inflate not only the reported gain and loss but both
// effort-kilometer figures derived from them.
func elevationChange(points []gpx.TrackPoint, noiseMeters float64) (gain, loss float64) {
	var baseline float64
	haveBaseline := false
	for i, p := range points {
		// Before the HasEle check on purpose, so the reset survives a new
		// segment whose first point happens to carry no elevation.
		if i > 0 && !gpx.SameSegment(points[i-1], p) {
			haveBaseline = false
		}
		if !p.HasEle {
			continue
		}
		if !haveBaseline {
			baseline = p.Ele
			haveBaseline = true
			continue
		}
		switch {
		case p.Ele >= baseline+noiseMeters:
			gain += p.Ele - baseline
			baseline = p.Ele
		case p.Ele <= baseline-noiseMeters:
			loss += baseline - p.Ele
			baseline = p.Ele
		}
	}
	return gain, loss
}
