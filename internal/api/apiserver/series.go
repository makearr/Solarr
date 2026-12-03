package apiserver

import "errors"

// ErrNotBuiltForMediaType is a feature the media type has no engine for yet; answered as 409 with the reason.
var ErrNotBuiltForMediaType = errors.New("apiserver: not built for this media type")

// ErrRenameOff is a rename asked of a library whose naming says never to rename existing files; answered as 409.
var ErrRenameOff = errors.New("apiserver: renaming existing files is off for this library")

// ErrInvalidChoice is a value the request named that the series cannot take (an unknown monitor option, a profile of
// another media type); answered as 400 with the reason.
var ErrInvalidChoice = errors.New("apiserver: invalid choice")

// ErrAddSpokenWord is an add of an audio drama or audiobook to a music library; the interface words it by its problem type.
var ErrAddSpokenWord = errors.New("apiserver: spoken word is not music")

// ErrSeriesNotFound is a series id that is not in the library asked about; answered as 404.
var ErrSeriesNotFound = errors.New("apiserver: series not found")

// ErrCandidateNotFound is an external id no metadata source knows, so there is nothing to add; answered as 404.
var ErrCandidateNotFound = errors.New("apiserver: no metadata source knows that id")

// ErrSeriesSourceUnavailable means no metadata provider could be reached; answered as 502.
var ErrSeriesSourceUnavailable = errors.New("apiserver: the metadata sources could not be reached")
