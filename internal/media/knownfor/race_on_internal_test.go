//go:build race

package knownfor

// raceDetector says this build runs under the race detector, whose instrumentation makes the pure-Go database many
// times slower, so a latency figure says nothing.
const raceDetector = true
