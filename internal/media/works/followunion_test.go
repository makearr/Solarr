package works_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
)

func TestUnionFollowCandidates_KeepsEveryTitleAnySourceListsOnce(t *testing.T) {
	first := []media.FollowCandidate{
		{Provider: "a", ExternalID: "1", Title: "The Long Road", Year: 2001},
		{Provider: "a", ExternalID: "2", Title: "Only Here", Year: 1999},
		{Provider: "a", ExternalID: "3", Title: "Same Name", Year: 1980},
	}
	second := []media.FollowCandidate{
		{Provider: "b", ExternalID: "x", Title: "The long road!", Year: 2001, PosterURL: "cover", Held: true},
		{Provider: "b", ExternalID: "y", Title: "Only Second", Year: 2010},
		{Provider: "b", ExternalID: "z", Title: "Renamed", Year: 1999, Also: map[string]string{"a": "2"}},
		{Provider: "b", ExternalID: "w", Title: "Same Name", Year: 2015},
		{Provider: "b", ExternalID: "u", Title: "Only Here"},
	}
	got := works.UnionFollowCandidates(first, second)
	want := []media.FollowCandidate{
		{Provider: "a", ExternalID: "1", Title: "The Long Road", Year: 2001, Also: map[string]string{"b": "x"}, PosterURL: "cover", Held: true},
		{Provider: "a", ExternalID: "2", Title: "Only Here", Year: 1999, Also: map[string]string{"b": "z"}},
		{Provider: "a", ExternalID: "3", Title: "Same Name", Year: 1980},
		{Provider: "b", ExternalID: "y", Title: "Only Second", Year: 2010},
		{Provider: "b", ExternalID: "w", Title: "Same Name", Year: 2015},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("union =\n%+v\nwant\n%+v", got, want)
	}
}
