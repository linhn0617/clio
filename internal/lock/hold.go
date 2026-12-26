package lock

// HoldState is what ProbeHold learned about a lock file.
type HoldState int

const (
	// HoldUnknown: there is no lock file, or the platform has no file locks.
	HoldUnknown HoldState = iota
	// HoldTaken: somebody holds it.
	HoldTaken
	// HoldFree: it exists and nobody holds it.
	HoldFree
)
