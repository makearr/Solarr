package apiserver

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
)

// GetFederationFileDigest reads a file in full, for a paired instance about to give up its own copy.
func (s *Server) GetFederationFileDigest(w http.ResponseWriter, r *http.Request, id int64) {
	peer, ok := s.pairedAccess(w, r)
	if !ok {
		return
	}
	if !peer.FetchFiles {
		writeProblem(w, s.logger, http.StatusForbidden, TypeForbidden, "Forbidden", "files are not shared with this instance")
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	file, ok := s.locateFile(w, r, access, id)
	if !ok {
		return
	}
	opened, err := s.fsys.Open(file.AbsolutePath)
	if err != nil {
		s.notFound(w, "the file is not on disk")
		return
	}
	defer func() { _ = opened.Close() }()
	sum := sha256.New()
	size, err := io.Copy(sum, opened)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, gen.FederationDigest{Size: size, Sha256: hex.EncodeToString(sum.Sum(nil))})
}
