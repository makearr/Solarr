package apiserver

import (
	"context"
	"math"
	"net/http"
	"sort"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/quality"
)

// furthestFileCount is how many files furthest below, and furthest above, the target the Insights lists show.
const furthestFileCount = 6

// sizeBins are the shares of the target size a file is sorted into, upper bounds in percent; the last is open.
var sizeBins = []struct {
	key   string
	below float64
}{{"under_50", 50}, {"50_to_80", 80}, {"80_to_120", 120}, {"120_to_200", 200}, {"over_200", 0}}

// sizeBinOf is the bin a file at ratio (1 is the target size) belongs in.
func sizeBinOf(ratio float64) string {
	percent := ratio * 100
	for _, bin := range sizeBins[:len(sizeBins)-1] {
		if percent < bin.below {
			return bin.key
		}
	}
	return sizeBins[len(sizeBins)-1].key
}

// FileRateView is one video file of a library with what its bitrate is judged from.
type FileRateView struct {
	MediaObjectID, WorkID int64
	Title, MediaRef       string
	SizeBytes, DurationMs int64
	OverallBitrate        int64
}

// FileRates answers a library's primary video files. Defined here, implemented by the caller.
type FileRates func(ctx context.Context, categoryID int64) ([]FileRateView, error)

// GetCategoryTargetSize judges every video file of a library against the bitrate its target expects.
func (s *Server) GetCategoryTargetSize(w http.ResponseWriter, r *http.Request, id int64) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	category, err := access.Category(id, settings.PermissionRead)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.fileRates == nil {
		s.unavailable(w, "file sizes are not available")
		return
	}
	out := gen.CategoryTargetSize{FurthestBelow: []gen.TargetSizeFile{}, FurthestAbove: []gen.TargetSizeFile{}, SizeDistribution: []gen.TargetSizeBin{}}
	expected := 0.0
	if category.QualityTarget != nil {
		expected, _ = quality.ExpectedKbps(*category.QualityTarget)
	}
	if expected <= 0 {
		note := "This library's target names no bitrate (a page or format target), so sizes are not compared."
		out.Note = &note
		writeJSON(w, s.logger, http.StatusOK, out)
		return
	}
	out.ExpectedKbps = int64(math.Round(expected))
	rows, err := s.fileRates(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	rows = onlyViewable(r.Context(), s, access, rows, func(row FileRateView) int64 { return row.WorkID })
	type judged struct {
		row   FileRateView
		ratio float64
	}
	var files []judged
	binCounts := map[string]int64{}
	for _, row := range rows {
		actual := float64(row.OverallBitrate) / 1000
		if row.SizeBytes > 0 && row.DurationMs > 0 {
			actual = float64(row.SizeBytes) * 8 / float64(row.DurationMs)
		}
		ratio, _, ok := quality.SizeRatio(*category.QualityTarget, actual)
		if !ok {
			continue
		}
		files = append(files, judged{row, ratio})
		binCounts[sizeBinOf(ratio)]++
		switch off := quality.Off(ratio); {
		case off < 0.10:
			out.OnTarget++
		case off < 0.25:
			out.ABitOff++
		case off < 0.50:
			out.FurtherOff++
		default:
			out.FarOff++
		}
	}
	out.Judged = int64(len(files))
	for _, bin := range sizeBins {
		out.SizeDistribution = append(out.SizeDistribution, gen.TargetSizeBin{Key: gen.TargetSizeBinKey(bin.key), Count: binCounts[bin.key]})
	}
	sort.SliceStable(files, func(a, b int) bool { return files[a].ratio < files[b].ratio })
	entryOf := func(file judged) gen.TargetSizeFile {
		entry := gen.TargetSizeFile{
			MediaObjectId: file.row.MediaObjectID, WorkId: file.row.WorkID, Title: file.row.Title, SizePct: int64(math.Round(file.ratio * 100)),
		}
		if file.row.MediaRef != "" {
			entry.MediaRef = &file.row.MediaRef
		}
		if file.row.SizeBytes > 0 {
			entry.SizeBytes = &file.row.SizeBytes
		}
		return entry
	}
	for _, file := range files {
		if file.ratio >= 1 || len(out.FurthestBelow) == furthestFileCount {
			break
		}
		out.FurthestBelow = append(out.FurthestBelow, entryOf(file))
	}
	for index := len(files) - 1; index >= 0; index-- {
		if files[index].ratio <= 1 || len(out.FurthestAbove) == furthestFileCount {
			break
		}
		out.FurthestAbove = append(out.FurthestAbove, entryOf(files[index]))
	}
	writeJSON(w, s.logger, http.StatusOK, out)
}
