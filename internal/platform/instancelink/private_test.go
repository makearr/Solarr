package instancelink

import "testing"

func TestSecureAddress(t *testing.T) {
	for address, want := range map[string]bool{
		"https://solarr.example.org": true, "http://solarr.example.org": false, "http://203.0.113.7:5454": false,
		"http://192.168.1.4:5454": true, "http://[fd00::4]:5454": true, "http://solarr:5454": true, "http://nas.local": true,
		"http://100.64.0.1": false, "": false,
	} {
		if got := SecureAddress(address); got != want {
			t.Errorf("%q = %t, want %t", address, got, want)
		}
	}
}
