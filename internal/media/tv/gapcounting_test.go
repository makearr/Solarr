package tv_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/tv"
)

func TestModuleCountsGapsOfEpisodesAndLeavesSpecialsOut(t *testing.T) {
	var counting media.GapCounting = tv.Module{}
	if mediaType, specials := counting.GapCounting(); mediaType != tv.MediaType || specials != "s00:%" {
		t.Errorf("gap rule = %q %q, want tv and the season 0 pattern", mediaType, specials)
	}
}
