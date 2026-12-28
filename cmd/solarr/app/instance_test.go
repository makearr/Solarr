package app

import "testing"

func TestReadableHost_IsEmptyOnlyForAContainersOwnID(t *testing.T) {
	for host, want := range map[string]string{"nas": "nas", "34647f6f92e4": "", "34647f6f92e4b": "34647f6f92e4b", "": ""} {
		if got := readableHost(host); got != want {
			t.Errorf("readableHost(%q) = %q, want %q", host, got, want)
		}
	}
}
