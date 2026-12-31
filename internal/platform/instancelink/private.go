package instancelink

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
)

// ErrNoOffer is a role that is not waiting for an answer.
var ErrNoOffer = errors.New("instancelink: no role is waiting for that account")

// SecureAddress says whether what is sent to address stays unread: HTTPS, or plain HTTP inside a private network.
func SecureAddress(address string) bool {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Hostname() == "" {
		return false
	}
	if parsed.Scheme == "https" {
		return true
	}
	return PrivateHost(parsed.Hostname())
}

// PrivateHost says whether a host is one of a private network. Names are judged by their form, not resolved.
func PrivateHost(host string) bool {
	if address, err := netip.ParseAddr(host); err == nil {
		address = address.Unmap()
		return address.IsPrivate() || address.IsLoopback() || address.IsLinkLocalUnicast()
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if !strings.Contains(host, ".") {
		return true
	}
	return slices.ContainsFunc([]string{".local", ".lan", ".home.arpa", ".internal", ".localhost"}, func(suffix string) bool {
		return strings.HasSuffix(host, suffix)
	})
}

// PrivateRemote says whether a request's socket address is one of a private network.
func PrivateRemote(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	_, parsed := netip.ParseAddr(host)
	return parsed == nil && PrivateHost(host)
}
