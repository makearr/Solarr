package parsecomic

import "testing"

func TestAnObfuscatedNameNamesNoSeries(t *testing.T) {
	name := "b0f3a91c77de4410a2c95e8d.cbz"
	if got, want := Parse(name), (Claim{Extension: "cbz"}); got != want {
		t.Errorf("Parse(%q) = %+v, want %+v", name, got, want)
	}
}
