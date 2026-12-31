package nodeagent

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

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
	if !m.due(orders, byHand.String(), now) {
		return nil
	}
	m.lost.Store(false)
	roots, err := m.calls.Roots(ctx)
	if err != nil {
		return err
	}
	findings, err := m.detect(ctx, roots, orders.Verify)
	if err != nil {
		return err
	}
	if err := m.calls.ReportPaths(ctx, gen.NodeFindings{InstanceId: m.agent.config.ID, Findings: findings}); err != nil {
		return err
	}
	m.detected, m.rootsVersion, m.verified = now, orders.RootsVersion, byHand.String()
	samples := map[int64][]pathmatch.Sample{}
	for _, root := range roots {
		samples[root.RootFolderId] = samplesOf(root)
	}
	m.mu.Lock()
	m.samples = samples
	m.mu.Unlock()
	m.empty = slices.ContainsFunc(roots, func(root gen.NodeRoot) bool { return len(root.Samples) == 0 })
	return nil
}

func (m *master) due(orders gen.NodeOrders, byHand string, now time.Time) bool {
	since := now.Sub(m.detected)
	return orders.Detect || m.detected.IsZero() || orders.RootsVersion != m.rootsVersion || byHand != m.verified ||
		since >= detectEvery || (m.empty && since >= detectNew) || (m.lost.Load() && since >= detectLost)
}

func samplesOf(root gen.NodeRoot) []pathmatch.Sample {
	samples := make([]pathmatch.Sample, len(root.Samples))
	for index, one := range root.Samples {
		samples[index] = pathmatch.Sample{RelPath: one.RelPath, SizeBytes: one.SizeBytes, QuickHash: one.QuickHash}
	}
	return samples
}

func (m *master) detect(ctx context.Context, roots []gen.NodeRoot, byHand []gen.NodeMapping) ([]gen.NodeFinding, error) {
	config := m.agent.config
	settle := func(wait time.Duration) { _ = config.Clock.Sleep(ctx, wait) }
	mounts, err := pathmatch.Mounts(config.FS)
	if err != nil {
		return nil, err
	}
	findings := []gen.NodeFinding{}
	for _, root := range roots {
		sample := pathmatch.RootSample{RootFolderID: root.RootFolderId, Path: root.Path, Samples: samplesOf(root)}
		if root.Proof != nil {
			sample.Proof = &pathmatch.Proof{Name: root.Proof.Name, Content: root.Proof.Content}
		}
		finding := gen.NodeFinding{RootFolderId: root.RootFolderId, State: gen.NodeFindingStateUnknown}
		if at := slices.IndexFunc(byHand, func(one gen.NodeMapping) bool { return one.RootFolderId == root.RootFolderId }); at >= 0 {
			// The person's path is used whatever the files say; the finding only tells whether they agree.
			folder := byHand[at].Path
			match := pathmatch.Match(config.FS, config.Hash, sample, []string{folder}, settle)
			finding.Path, finding.Manual, finding.State = folder, true, gen.NodeFindingStateMapped
			finding.Verified = match.Proven
		} else {
			candidates, err := pathmatch.Candidates(config.FS, root.Path, config.ExtraPaths)
			if err != nil {
				return nil, err
			}
			match := pathmatch.Match(config.FS, config.Hash, sample, candidates, settle)
			switch match.State {
			case pathmatch.Mapped:
				finding.State, finding.Path, finding.Verified = gen.NodeFindingStateMapped, match.Path, match.Proven
			case pathmatch.Unmapped:
				finding.State = gen.NodeFindingStateMissing
			}
		}
		if finding.State == gen.NodeFindingStateMapped {
			finding.Local = pathmatch.Local(mounts, finding.Path)
			// A folder found by its content alone may be a copy, so only a person's word lets it be written.
			finding.Writable = root.Writable && (finding.Manual || finding.Verified) && pathmatch.Writable(config.FS, finding.Path, config.BinDir)
		}
		findings = append(findings, finding)
	}
	return findings, nil
}
