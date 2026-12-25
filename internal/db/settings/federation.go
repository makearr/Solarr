package settings

import (
	"strings"
	"time"
)

// The federation settings and their defaults.
const (
	KeyPublicIPURLs  = "federation.public_ip_url"
	KeyPeerTimeoutMs = "federation.peer_timeout_ms"
	KeyPeerTransfers = "federation.transfers_parallel"

	DefaultPublicIPURLs  = "https://api.ipify.org,https://icanhazip.com"
	DefaultPeerTimeoutMs = 2000
	DefaultPeerTransfers = 2
)

// PublicIPURLs are the echo services, in the order they are tried.
func (s *Snapshot) PublicIPURLs() []string {
	stored := s.policy[KeyPublicIPURLs]
	if stored == "" {
		stored = DefaultPublicIPURLs
	}
	var urls []string
	for _, one := range strings.Split(stored, ",") {
		if one = strings.TrimSpace(one); one != "" {
			urls = append(urls, one)
		}
	}
	return urls
}

// PeerTimeout bounds one call to a paired instance.
func (s *Snapshot) PeerTimeout() time.Duration {
	return time.Duration(min(max(s.policyInt(KeyPeerTimeoutMs, DefaultPeerTimeoutMs), 200), 30000)) * time.Millisecond
}

// PeerTransfers is how many files are fetched from paired instances at once.
func (s *Snapshot) PeerTransfers() int {
	return int(min(max(s.policyInt(KeyPeerTransfers, DefaultPeerTransfers), 1), 8))
}
