// Package audiotruth judges what an audio file's samples say against what its container claims. It is pure: the
// measuring is internal/scanning/audiofacts. Every verdict fails open: a fact that could not be measured says nothing.
package audiotruth

import "github.com/makearr/Solarr/internal/identify/model"

// AlgoVersion is stored with each measurement; raising it has every file measured again.
const AlgoVersion = 1

// Origin says whether a lossless file looks made from a lossy one.
type Origin string

// The origins: unknown is "could not tell", which never counts against a file.
const (
	OriginNone    Origin = "none"
	OriginSuspect Origin = "suspect_128"
	OriginUnknown Origin = "unknown"
)

// MD5State is how a FLAC's own audio checksum compares with what its frames decode to.
type MD5State string

// The states of the FLAC checksum.
const (
	MD5OK       MD5State = "ok"
	MD5Mismatch MD5State = "mismatch"
	MD5Unset    MD5State = "unset"
	MD5Unknown  MD5State = "unknown"
)

// Facts are the measured truths of one audio file.
type Facts struct {
	// ContainerMs is the length the file states; 0 when it states none.
	ContainerMs int64
	Lossless    bool
	// DSD is decoded at another rate than it is stored at, so its decoded length says nothing.
	DSD bool
	// Decoded says the full decode ran; the three fields below mean nothing without it.
	Decoded              bool
	DecodedMs, SilenceMs int64
	DecodeErrors         int64
	LossyOrigin          Origin
	Slices               []model.BandLevel
	FlacMD5              MD5State
}
