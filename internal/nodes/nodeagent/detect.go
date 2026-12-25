package nodeagent

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/api/apiclient/gen"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
)

// look searches for the instance's root folders when there is a reason to, and says where they are.
func (m *master) look(ctx context.Context, orders gen.NodeOrders) error {
	now := m.agent.config.Clock.Now()
	// A path set by hand is checked once, and again when it changes.
	var byHand strings.Builder
	for _, one := range orders.Verify {
		fmt.Fprintf(&byHand, "%d=%s;", one.RootFolderId, one.Path)
	}
	due := orders.Detect || m.detected.IsZero() || orders.RootsVersion != m.rootsVersion ||
		byHand.String() != m.verified || now.Sub(m.detected) >= detectEvery
	if !due {
		return nil
	}
	roots, err := m.calls.Roots(ctx)
	if err != nil {
		return err
	}
	findings, err := m.detect(roots, orders.Verify)
	if err != nil {
		return err
	}
	if err := m.calls.ReportPaths(ctx, gen.NodeFindings{InstanceId: m.agent.config.ID, Findings: findings}); err != nil {
		return err
	}
	m.detected, m.rootsVersion, m.verified = now, orders.RootsVersion, byHand.String()
	return nil
}

func (m *master) detect(roots []gen.NodeRoot, byHand []gen.NodeMapping) ([]gen.NodeFinding, error) {
	config := m.agent.config
	mounts, err := pathmatch.Mounts(config.FS)
	if err != nil {
		return nil, err
	}
	findings := []gen.NodeFinding{}
	for _, root := range roots {
		sample := pathmatch.RootSample{RootFolderID: root.RootFolderId, Path: root.Path}
		for _, one := range root.Samples {
			sample.Samples = append(sample.Samples, pathmatch.Sample{RelPath: one.RelPath, SizeBytes: one.SizeBytes, QuickHash: one.QuickHash})
		}
		finding := gen.NodeFinding{RootFolderId: root.RootFolderId, State: gen.NodeFindingStateUnknown}
		if at := slices.IndexFunc(byHand, func(one gen.NodeMapping) bool { return one.RootFolderId == root.RootFolderId }); at >= 0 {
			// The person's path is used whatever the files say; the finding only tells whether they agree.
			folder := byHand[at].Path
			match := pathmatch.Match(config.FS, config.Hash, sample, []string{folder})
			finding.Path, finding.Manual, finding.State = folder, true, gen.NodeFindingStateMapped
			finding.Verified = match.State == pathmatch.Mapped
		} else {
			candidates, err := pathmatch.Candidates(config.FS, root.Path, config.ExtraPaths)
			if err != nil {
				return nil, err
			}
			match := pathmatch.Match(config.FS, config.Hash, sample, candidates)
			switch match.State {
			case pathmatch.Mapped:
				finding.State, finding.Path, finding.Verified = gen.NodeFindingStateMapped, match.Path, true
			case pathmatch.Unmapped:
				finding.State = gen.NodeFindingStateMissing
			}
		}
		if finding.State == gen.NodeFindingStateMapped {
			finding.Local = pathmatch.Local(mounts, finding.Path)
			finding.Writable = root.Writable && pathmatch.Writable(config.FS, finding.Path, config.BinDir)
		}
		findings = append(findings, finding)
	}
	return findings, nil
}
