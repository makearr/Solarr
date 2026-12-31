package model

// SignalShare is one signal's part in a confidence: what was compared, how far it agreed and what it added.
type SignalShare struct {
	Kind   string
	Source string
	// Agreement is 0 (contradicts) to 1 (agrees).
	Agreement   float64
	Reliability float64
	// Share is the log-odds it added to the confidence, negative against.
	Share float64
}
