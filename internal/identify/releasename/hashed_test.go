package releasename

import "testing"

func TestHashed(t *testing.T) {
	for name, want := range map[string]bool{
		"185d86a343e39f3341e35c4dad3f9959":       true,
		"76El6LcgLzqb426WoVFg1vVVVGx4uCYopQkfjm": true,
		"ah63jka93jf0jh26ahjas961":               true,
		"abcdefghijkl123":                        true,
		"abc.xyz.af6021c37f7852":                 true,
		"123":                                    true,
		`password - "bdc4" yEnc`:                 true,
		"Copper.Lantern.2019.1080p.WEB-DL-GRP":   false,
		"CopperLanternCopperLanternCopper":       false,
		"1917":                                   false,
		"Copper Lantern":                         false,
	} {
		if got := Hashed(name); got != want {
			t.Errorf("%q: %v, want %v", name, got, want)
		}
	}
}
