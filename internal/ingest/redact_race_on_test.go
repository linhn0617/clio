//go:build race

package ingest

// The race detector makes the neighbour rounds about ten times slower.
const raceDetector = true
