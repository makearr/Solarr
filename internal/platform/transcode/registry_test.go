package transcode

import (
	"strings"
	"testing"
)

// With every parameter at its default the manual form is the medium level, so a person moving from a level to manual starts where they were.
func TestFilterRegistry_ManualAtDefaultsIsMedium(t *testing.T) {
	for _, def := range FilterRegistry {
		manual, err := def.Expression(ManualStrength, nil)
		if err != nil || manual != def.Levels[1] {
			t.Errorf("%s: manual at defaults = %q (%v), want the medium level %q", def.Kind, manual, err, def.Levels[1])
		}
		if strings.Contains(manual, "{") {
			t.Errorf("%s: a parameter is left unreplaced in %q", def.Kind, manual)
		}
	}
}

func TestFilterDef_ManualValuesAreHeldWithinTheirRange(t *testing.T) {
	def, _ := LookupFilter("bass")
	got, err := def.Expression(ManualStrength, map[string]float64{"gain": 99})
	if err != nil || got != "bass=g=20" {
		t.Errorf("an out-of-range gain = %q, %v; want it held at 20", got, err)
	}
	if _, err := def.Expression("loud", nil); err == nil {
		t.Error("an unknown level was accepted")
	}
}

func TestFilterRegistry_KindsAreUniquePerStream(t *testing.T) {
	seen := map[string]bool{}
	for _, def := range FilterRegistry {
		if seen[def.Kind] {
			t.Errorf("kind %q is registered twice", def.Kind)
		}
		seen[def.Kind] = true
	}
}
