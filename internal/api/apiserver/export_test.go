package apiserver

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
)

// WriteErrorForTest exposes the domain-error mapping to the package's external test.
func WriteErrorForTest(w http.ResponseWriter, logger *slog.Logger, err error) {
	writeError(w, logger, err)
}

// IsNearReserveForTest exposes todo 4.8's own "near reserve" threshold to
// the package's external test.
func IsNearReserveForTest(online bool, freeBytes *int64, minFreeBytes int64) bool {
	return isNearReserve(online, freeBytes, minFreeBytes)
}

// CategoriesWithOfflineFilesForTest exposes todo 4.18's own settings.db/
// library.db composition to the package's external test.
func (s *Server) CategoriesWithOfflineFilesForTest(ctx context.Context, access authz.Access) []CategoryOfflineFiles {
	return s.categoriesWithOfflineFiles(ctx, access)
}

// AlbumStatusForTest exposes the album colour rule to the package's external test.
func AlbumStatusForTest(row PersonWorkRow, now time.Time) string {
	return string(albumStatus(row, now))
}

// TranscodeTargetForTest exposes the quality-to-target mapping.
func TranscodeTargetForTest(quality string, policy settings.StreamingSettings, file PlaybackFile) (int64, int64) {
	return transcodeTarget(quality, policy, file)
}

// DirectPlayLikelyForTest exposes the player's direct-play heuristic.
func DirectPlayLikelyForTest(file PlaybackFile, kind string) bool {
	return directPlayLikely(file, kind)
}

// ServeLibraryFile is the file sending no route mounts yet.
func (s *Server) ServeLibraryFile(w http.ResponseWriter, r *http.Request, mediaObjectID int64, access authz.Access) {
	s.serveLibraryFile(w, r, mediaObjectID, access)
}
