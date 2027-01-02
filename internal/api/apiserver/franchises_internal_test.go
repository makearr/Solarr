package apiserver

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
)

type absentFranchises struct{ Franchises }

func (absentFranchises) AbsentKeys(context.Context, []int64) (map[int64][]string, error) {
	return map[int64][]string{1: {"p:1", "p:2"}}, nil
}

func TestAnIgnoredLackedWorkLeavesTheCountOfTheListAndOfThePageAlike(t *testing.T) {
	ignored := map[string]bool{"p:2": true}
	total := 3
	held, one, two := int64(7), "1", "2"
	provider := "p"
	list := []gen.Franchise{{Id: 1, Total: &total, Members: []gen.FranchiseMember{{WorkId: &held}}}}
	if err := (&Server{franchises: absentFranchises{}}).uncountIgnored(t.Context(), list, ignored); err != nil {
		t.Fatal(err)
	}
	page := withoutIgnoredMembers(gen.Franchise{Id: 1, Total: &total, Members: []gen.FranchiseMember{
		{WorkId: &held}, {Provider: &provider, ExternalId: &one}, {Provider: &provider, ExternalId: &two},
	}}, ignored)
	if *list[0].Total != 2 || *page.Total != 2 || total != 3 {
		t.Errorf("list counts %d, page %d, want 2 in both and the stored %d untouched", *list[0].Total, *page.Total, total)
	}
}
