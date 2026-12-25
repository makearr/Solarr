package instancelink

import (
	"errors"
	"time"

	"github.com/makearr/Solarr/internal/platform/secrets"
)

var (
	// ErrSelf is pairing with this very instance.
	ErrSelf = errors.New("instancelink: that is this instance")
	// ErrKnown is an instance already paired under another key.
	ErrKnown = errors.New("instancelink: that instance is already paired")
	// ErrState is an action the pairing's state does not allow.
	ErrState = errors.New("instancelink: the pairing is not in a state for that")
	// ErrOffline is a peer that is not answering; callers take the way they would without it.
	ErrOffline = errors.New("instancelink: the instance is offline")
	// ErrTooMany is more unanswered offers than are kept.
	ErrTooMany = errors.New("instancelink: too many pairing requests are waiting")
)

// OfferedPairing is a pairing request as it arrived.
type OfferedPairing struct {
	InstanceID, Name, URL string
	Key                   secrets.Secret
}

// Member is an instance as far as a provider can tell it apart: the address it calls from and what it asks.
type Member struct {
	IP        string
	Providers []string
}

// PeerStatus is how a peer stands.
type PeerStatus struct {
	// SameAddress is "same" or "different" when both public addresses are known, else empty.
	SameAddress                            string
	Online, Incompatible, Refused, Reverse bool
	Version                                string
	// Skew is set when the clocks disagree by more than is tolerated.
	Skew time.Duration
}
