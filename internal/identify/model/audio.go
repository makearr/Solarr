package model

// BandLevel is what one slice of a lossless file measured: the mean level between 13 and 15.5 kHz and above 19.5 kHz.
// TopDB is nil when the slice was too quiet in the middle band to say anything.
type BandLevel struct {
	Offset float64  `json:"offset"`
	MidDB  *float64 `json:"mid_db,omitempty"`
	TopDB  *float64 `json:"top_db,omitempty"`
}
