package nodes

import "time"

// Presence is how a remote node stands by when it was last heard from.
type Presence string

// The presences: an unreachable node gets nothing new but keeps what it runs; an offline one loses it.
const (
	Online      Presence = "online"
	Unreachable Presence = "unreachable"
	Offline     Presence = "offline"
)

// Liveness judges a node by its last contact; a node never heard from is offline.
func Liveness(now, lastContact time.Time, unreachable, grace time.Duration) Presence {
	quiet := now.Sub(lastContact)
	switch {
	case lastContact.IsZero() || quiet > grace:
		return Offline
	case quiet > unreachable:
		return Unreachable
	}
	return Online
}
