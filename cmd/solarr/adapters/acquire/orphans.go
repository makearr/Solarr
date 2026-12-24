package acquire

import (
	"context"

	"github.com/makearr/Solarr/internal/acquiring/orphans"
	"github.com/makearr/Solarr/internal/api/apiserver/gen"
)

// Orphans previews the clean-up of Solarr's download categories.
type Orphans struct{ Finder orphans.Finder }

// PreviewOrphans implements apiserver.OrphanPreviewer.
func (o Orphans) PreviewOrphans(ctx context.Context) (gen.OrphanPreview, error) {
	report, err := o.Finder.Scan(ctx)
	if err != nil {
		return gen.OrphanPreview{}, err
	}
	preview := gen.OrphanPreview{Checked: report.Checked}
	if report.Blocked != "" {
		blocked := gen.OrphanPreviewBlocked(report.Blocked)
		preview.Blocked, preview.BlockedClient = &blocked, &report.BlockedClient
	}
	preview.Entries = make([]struct {
		Bytes    int64  `json:"bytes"`
		Category string `json:"category"`
		Client   string `json:"client"`
		Path     string `json:"path"`
	}, len(report.Entries))
	for i, entry := range report.Entries {
		out := &preview.Entries[i]
		out.Bytes, out.Category, out.Client, out.Path = entry.Bytes, entry.Category, entry.Client, entry.Path
	}
	preview.Skipped = make([]struct {
		Category string                         `json:"category"`
		Client   string                         `json:"client"`
		Folder   string                         `json:"folder"`
		Reason   gen.OrphanPreviewSkippedReason `json:"reason"`
	}, len(report.Skipped))
	for i, skipped := range report.Skipped {
		out := &preview.Skipped[i]
		out.Category, out.Client, out.Folder = skipped.Category, skipped.Client, skipped.Folder
		out.Reason = gen.OrphanPreviewSkippedReason(skipped.Reason)
	}
	return preview, nil
}
