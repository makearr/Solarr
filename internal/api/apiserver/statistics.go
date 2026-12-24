package apiserver

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
)

// StatisticsFigure is one rollup row of a library.
type StatisticsFigure struct {
	Key   string
	Value float64
	Count int64
}

// StatisticsView is what the last rollup computed for one library; ComputedAt is zero before the first run.
type StatisticsView struct {
	ComputedAt         time.Time
	WindowDays         int
	FilesByCodec       []StatisticsFigure
	FilesBySize        []StatisticsFigure
	FilesByVideoCodec  []StatisticsFigure
	FilesByResolution  []StatisticsFigure
	FilesByHDR         []StatisticsFigure
	FilesByAudio       []StatisticsFigure
	SeriesSize         []StatisticsFigure
	SeriesGaps         []StatisticsFigure
	SizePerHour        []StatisticsFigure
	VideoBitrate       []StatisticsFigure
	WorksByState       []StatisticsFigure
	DownloadsByState   []StatisticsFigure
	GrowthByMonth      []StatisticsFigure
	DecisionsByOutcome []StatisticsFigure
	Searches           []StatisticsFigure
	MostSearched       []StatisticsFigure
	Indexers           []StatisticsFigure
	BelowCutoff        []StatisticsFigure
	BelowTarget        []StatisticsFigure
	WorstFiles         []StatisticsFigure
	Unidentified       []StatisticsFigure
}

// StatisticsReader answers a library's statistics from stat_rollup (section 21.12).
type StatisticsReader interface {
	CategoryStatistics(ctx context.Context, categoryID int64) (StatisticsView, error)
}

// GetCategoryStatistics answers one library's rolled-up figures; a library the caller cannot read is 404.
func (s *Server) GetCategoryStatistics(w http.ResponseWriter, r *http.Request, id int64) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if _, err := access.Category(id, settings.PermissionRead); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.statistics == nil {
		s.unavailable(w, "statistics are not available")
		return
	}
	view, err := s.statistics.CategoryStatistics(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	out := gen.CategoryStatistics{
		WindowDays:         view.WindowDays,
		FilesByCodec:       make([]gen.StatisticsFiles, len(view.FilesByCodec)),
		WorksByState:       counts(view.WorksByState),
		DownloadsByState:   counts(view.DownloadsByState),
		DecisionsByOutcome: counts(view.DecisionsByOutcome),
		GrowthByMonth:      make([]gen.StatisticsFiles, len(view.GrowthByMonth)),
	}
	for index, figure := range view.GrowthByMonth {
		out.GrowthByMonth[index] = gen.StatisticsFiles{Key: figure.Key, Files: figure.Count, Bytes: int64(figure.Value)}
	}
	for index, figure := range view.FilesByCodec {
		out.FilesByCodec[index] = gen.StatisticsFiles{Key: figure.Key, Files: figure.Count, Bytes: int64(figure.Value)}
	}
	files := func(figures []StatisticsFigure) *[]gen.StatisticsFiles {
		if len(figures) == 0 {
			return nil
		}
		out := make([]gen.StatisticsFiles, len(figures))
		for index, figure := range figures {
			out[index] = gen.StatisticsFiles{Key: figure.Key, Files: figure.Count, Bytes: int64(figure.Value)}
		}
		return &out
	}
	if len(view.BelowCutoff) > 0 {
		targets := make([]gen.StatisticsTarget, len(view.BelowCutoff))
		for index, figure := range view.BelowCutoff {
			targets[index] = gen.StatisticsTarget{Key: figure.Key, Judged: figure.Count, BelowCutoff: int64(figure.Value)}
			for _, below := range view.BelowTarget {
				if below.Key == figure.Key {
					targets[index].BelowTarget = int64(below.Value)
				}
			}
		}
		out.QualityVsTarget = &targets
	}
	out.WorstFiles = viewableRows(r.Context(), s, access, worstFiles(view.WorstFiles), func(file gen.StatisticsWorstFile) int64 { return file.WorkId })
	out.FilesByVideoCodec, out.FilesByResolution = files(view.FilesByVideoCodec), files(view.FilesByResolution)
	out.FilesBySize = files(view.FilesBySize)
	out.FilesByHdr, out.FilesByAudio = files(view.FilesByHDR), files(view.FilesByAudio)
	seriesID := func(series gen.StatisticsSeries) int64 { return series.SeriesId }
	out.SeriesBySize = viewableRows(r.Context(), s, access, seriesFigures(view.SeriesSize, false), seriesID)
	out.SeriesGaps = viewableRows(r.Context(), s, access, seriesFigures(view.SeriesGaps, true), seriesID)
	out.SizePerHour = pictureFigures(view.SizePerHour, view.VideoBitrate)
	out.Searches = searchFigures(view.Searches)
	out.MostSearched = viewableRows(r.Context(), s, access, mostSearched(view.MostSearched), func(item gen.StatisticsSearchedItem) int64 { return item.WorkId })
	out.Indexers = indexerFigures(view.Indexers)
	for _, figure := range view.Unidentified {
		out.FilesUnidentified = &figure.Count
	}
	if !view.ComputedAt.IsZero() {
		out.ComputedAt = &view.ComputedAt
	}
	writeJSON(w, s.logger, http.StatusOK, out)
}

// viewableRows is onlyViewable for an optional list: absent stays absent, and so does one with nothing left to show.
func viewableRows[T any](ctx context.Context, s *Server, access authz.Access, rows *[]T, workID func(T) int64) *[]T {
	if rows == nil {
		return nil
	}
	kept := onlyViewable(ctx, s, access, *rows, workID)
	if len(kept) == 0 {
		return nil
	}
	return &kept
}

func counts(figures []StatisticsFigure) []gen.StatisticsCount {
	out := make([]gen.StatisticsCount, len(figures))
	for index, figure := range figures {
		out[index] = gen.StatisticsCount{Key: figure.Key, Count: figure.Count}
	}
	return out
}

// seriesFigures reads "<work id>|<title>" keys; for size lists value is bytes and count files, for gap lists value is
// the aired episodes missing and count the ones still to come.
func seriesFigures(figures []StatisticsFigure, gaps bool) *[]gen.StatisticsSeries {
	if len(figures) == 0 {
		return nil
	}
	out := make([]gen.StatisticsSeries, 0, len(figures))
	for _, figure := range figures {
		id, title, found := strings.Cut(figure.Key, "|")
		workID, err := strconv.ParseInt(id, 10, 64)
		if !found || err != nil {
			continue
		}
		row := gen.StatisticsSeries{SeriesId: workID, Title: title}
		if gaps {
			row.Missing, row.Unaired = new(int64(figure.Value)), new(figure.Count)
		} else {
			row.Bytes, row.Files = new(int64(figure.Value)), new(figure.Count)
		}
		out = append(out, row)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if gaps {
			return derefOr(out[i].Missing, 0) > derefOr(out[j].Missing, 0)
		}
		return derefOr(out[i].Bytes, 0) > derefOr(out[j].Bytes, 0)
	})
	return &out
}

// pictureFigures joins bytes per hour with the average video bitrate of the same resolution and codec.
func pictureFigures(perHour, bitrate []StatisticsFigure) *[]gen.StatisticsPicture {
	if len(perHour) == 0 {
		return nil
	}
	kbps := make(map[string]int64, len(bitrate))
	for _, figure := range bitrate {
		kbps[figure.Key] = int64(figure.Value)
	}
	out := make([]gen.StatisticsPicture, len(perHour))
	for i, figure := range perHour {
		out[i] = gen.StatisticsPicture{Key: figure.Key, Files: figure.Count, BytesPerHour: int64(figure.Value), VideoKbps: kbps[figure.Key]}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Files > out[j].Files })
	return &out
}

// searchFigures reads the "searched" and "found" counts; nil before the first search was logged.
func searchFigures(figures []StatisticsFigure) *gen.StatisticsSearches {
	if len(figures) == 0 {
		return nil
	}
	var out gen.StatisticsSearches
	for _, figure := range figures {
		switch figure.Key {
		case "searched":
			out.Searched = figure.Count
		case "found":
			out.Found = figure.Count
		}
	}
	return &out
}

// indexerFigures reads "<indexer>|<kind>" keys into one row per indexer, the busiest first.
func indexerFigures(figures []StatisticsFigure) *[]gen.StatisticsIndexer {
	byName := map[string]int{}
	var out []gen.StatisticsIndexer
	for _, figure := range figures {
		name, kind, found := strings.Cut(figure.Key, "|")
		if !found {
			continue
		}
		index, known := byName[name]
		if !known {
			index = len(out)
			byName[name] = index
			out = append(out, gen.StatisticsIndexer{Name: name})
		}
		row := &out[index]
		switch kind {
		case "grabbed":
			row.Grabbed = figure.Count
		case "imported":
			row.Imported = figure.Count
		case "failed":
			row.Failed = figure.Count
		}
	}
	if len(out) == 0 {
		return nil
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Grabbed > out[j].Grabbed })
	return &out
}

// mostSearched reads "<work id>|<media ref>|<lead>|<title>" keys, value the searches and count the last one's time.
func mostSearched(figures []StatisticsFigure) *[]gen.StatisticsSearchedItem {
	if len(figures) == 0 {
		return nil
	}
	out := make([]gen.StatisticsSearchedItem, 0, len(figures))
	for _, figure := range figures {
		parts := strings.SplitN(figure.Key, "|", 4)
		if len(parts) != 4 {
			continue
		}
		workID, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil {
			continue
		}
		item := gen.StatisticsSearchedItem{
			WorkId: workID, Title: parts[3], Searches: int64(figure.Value), LastSearchedAt: time.Unix(figure.Count, 0).UTC(),
		}
		if parts[1] != "" {
			item.MediaRef = &parts[1]
		}
		if parts[2] != "" {
			item.Lead = &parts[2]
		}
		out = append(out, item)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Searches > out[j].Searches })
	return &out
}

// worstFiles reads StatWorstFiles keys, "<media type>|<work id>|<media ref>|<percent>|<title>", the closest to the target last.
func worstFiles(figures []StatisticsFigure) *[]gen.StatisticsWorstFile {
	if len(figures) == 0 {
		return nil
	}
	out := make([]gen.StatisticsWorstFile, 0, len(figures))
	for _, figure := range figures {
		parts := strings.SplitN(figure.Key, "|", 5)
		if len(parts) != 5 {
			continue
		}
		workID, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			continue
		}
		file := gen.StatisticsWorstFile{MediaType: parts[0], WorkId: workID, Title: parts[4], Percent: int64(figure.Value)}
		if parts[2] != "" {
			file.MediaRef = &parts[2]
		}
		out = append(out, file)
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Percent < out[b].Percent })
	return &out
}
