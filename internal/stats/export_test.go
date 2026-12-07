package stats

// Exported aliases so black-box (stats_test) tests can exercise the unexported
// helpers directly. Compiled only during testing.
var (
	HaversineKm          = haversineKm
	ElevationChange      = elevationChange
	EffortKmClimb        = effortKmClimb
	EffortKmClimbDescent = effortKmClimbDescent
	EffortSpeedKmh       = effortSpeedKmh
	DetectPauses         = detectPauses
	KilometerSplits      = kilometerSplits
)
