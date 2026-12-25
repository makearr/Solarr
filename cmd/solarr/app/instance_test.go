package app

import "testing"

func TestReadableName_ReplacesOnlyAContainersOwnID(t *testing.T) {
	for _, tt := range []struct{ host, id, want string }{
		{"nas", "9f31c2", "nas"},
		{"34647f6f92e4", "9f31c2", "solarr-9f31"},
		{"34647f6f92e4b", "9f31c2", "34647f6f92e4b"},
		{"", "", "solarr"},
	} {
		if got := readableName(tt.host, "solarr", tt.id); got != tt.want {
			t.Errorf("readableName(%q, %q) = %q, want %q", tt.host, tt.id, got, tt.want)
		}
	}
}
