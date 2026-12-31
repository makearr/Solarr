package apiserver

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/platform/pathmatch"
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

// LookFederationFileProof says whether the folder holding a file shows what the caller wrote beside its own copy.
func (s *Server) LookFederationFileProof(w http.ResponseWriter, r *http.Request, id int64) {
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
	var body gen.SameFolderProof
	if !s.decodeBody(w, r, maxPeerBody, &body, "expected a proof") {
		return
	}
	if _, ok := s.locateFile(w, r, access, id); !ok {
		return
	}
	files, err := s.playback.LocatePlayback(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	settle := func(wait time.Duration) { _ = s.wall.Sleep(r.Context(), wait) }
	seen := false
	for _, file := range files {
		// A file that is not on disk here says nothing about where the caller's lies.
		if _, err := s.fsys.Stat(file.AbsolutePath); err != nil {
			s.notFound(w, "the file is not on disk")
			return
		}
		seen = seen || pathmatch.Beside(s.fsys, file.AbsolutePath, pathmatch.Proof{Name: body.Name, Content: body.Content}, settle)
	}
	writeJSON(w, s.logger, http.StatusOK, gen.FederationProofSeen{Seen: seen})
}
