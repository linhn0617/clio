//go:build !unix

package lock

// Hold does nothing without flock; ProbeHold then reports HoldUnknown.
func Hold(string) (release func(), err error) { return func() {}, nil }

// ProbeHold reports HoldUnknown: there is no lock to ask.
func ProbeHold(string) HoldState { return HoldUnknown }
