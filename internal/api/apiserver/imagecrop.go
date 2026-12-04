package apiserver

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
)

// ErrBadImageCrop is a crop that does not lie inside the picture; ErrImageNotAllowed an address Solarr does not serve.
var (
	ErrBadImageCrop     = errors.New("apiserver: the crop is not inside the picture")
	ErrImageNotAllowed  = errors.New("apiserver: that is not an image address Solarr serves")
	ErrImageUnavailable = errors.New("apiserver: the picture is not available")
)

// ImageCropView is the part of a picture to keep, as fractions of its width and height.
type ImageCropView struct{ X, Y, Width, Height float64 }

// ImageSubject names the work or person whose picture in use the address is, so its own recorded copy is made again; the zero value names none.
type ImageSubject struct {
	Type string
	ID   int64
}

// ImageVersionsView is what changes a cropped picture's address: by provider address, and by the work or person whose own copy it is.
type ImageVersionsView struct {
	Addresses     map[string]int64
	Works, People map[int64]int64
}

// ImageCrops keeps the crops people choose and makes the pictures again with them; cmd/solarr/adapters has the real one.
type ImageCrops interface {
	Get(ctx context.Context, address string) (ImageCropView, bool, error)
	// Set keeps the crop and makes the picture again with it.
	Set(ctx context.Context, address string, crop ImageCropView, subject ImageSubject) error
	Delete(ctx context.Context, address string, subject ImageSubject) error
	// Versions are the versions pictures that have been cropped are asked for under.
	Versions(ctx context.Context) (ImageVersionsView, error)
	// Original is the picture as its provider serves it, with its content type.
	Original(ctx context.Context, address string) ([]byte, string, error)
}

func (s *Server) imageCrops(w http.ResponseWriter) (ImageCrops, bool) {
	if s.imageCropper == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "cropping images is not available")
		return nil, false
	}
	return s.imageCropper, true
}

// cropProblem answers a crop refusal and says whether err was one.
func (s *Server) cropProblem(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, ErrBadImageCrop):
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "the crop must lie inside the picture and keep a meaningful part of it")
	case errors.Is(err, ErrImageNotAllowed):
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "that is not an image address Solarr serves")
	case errors.Is(err, ErrImageUnavailable):
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "the picture is not available")
	default:
		writeError(w, s.logger, err)
	}
	return true
}

// GetImageCrop answers the crop of a picture. Administrator only.
func (s *Server) GetImageCrop(w http.ResponseWriter, r *http.Request, params gen.GetImageCropParams) {
	if !s.requireAdministrator(w, r) {
		return
	}
	crops, ok := s.imageCrops(w)
	if !ok {
		return
	}
	crop, found, err := crops.Get(r.Context(), params.Url)
	if s.cropProblem(w, err) {
		return
	}
	state := gen.ImageCropState{}
	if found {
		state.Crop = &gen.ImageCrop{X: crop.X, Y: crop.Y, Width: crop.Width, Height: crop.Height}
	}
	writeJSON(w, s.logger, http.StatusOK, state)
}

// SetImageCrop keeps a crop and makes the picture again with it. Administrator only.
func (s *Server) SetImageCrop(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	crops, ok := s.imageCrops(w)
	if !ok {
		return
	}
	var body gen.ImageCropRequest
	if !s.decodeBody(w, r, maxSetupBody, &body, "expected a JSON object with url and crop") {
		return
	}
	subject := ImageSubject{}
	if body.SubjectType != nil && body.SubjectId != nil {
		subject = ImageSubject{Type: string(*body.SubjectType), ID: *body.SubjectId}
	}
	err := crops.Set(r.Context(), body.Url, ImageCropView{X: body.Crop.X, Y: body.Crop.Y, Width: body.Crop.Width, Height: body.Crop.Height}, subject)
	if s.cropProblem(w, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DeleteImageCrop shows the whole picture again. Administrator only.
func (s *Server) DeleteImageCrop(w http.ResponseWriter, r *http.Request, params gen.DeleteImageCropParams) {
	if !s.requireAdministrator(w, r) {
		return
	}
	crops, ok := s.imageCrops(w)
	if !ok {
		return
	}
	subject := ImageSubject{}
	if params.SubjectType != nil && params.SubjectId != nil {
		subject = ImageSubject{Type: string(*params.SubjectType), ID: *params.SubjectId}
	}
	if s.cropProblem(w, crops.Delete(r.Context(), params.Url, subject)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetOriginalImage answers a provider's picture uncropped, for choosing the part to keep. Administrator only.
func (s *Server) GetOriginalImage(w http.ResponseWriter, r *http.Request, params gen.GetOriginalImageParams) {
	if !s.requireAdministrator(w, r) {
		return
	}
	crops, ok := s.imageCrops(w)
	if !ok {
		return
	}
	bytes, contentType, err := crops.Original(r.Context(), params.Url)
	if s.cropProblem(w, err) {
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(bytes)
}

// GetImageVersions answers the versions of the pictures that have been cropped, which the interface adds to their
// addresses so a browser that kept the uncropped one asks again. Any signed-in user may ask.
func (s *Server) GetImageVersions(w http.ResponseWriter, r *http.Request) {
	if _, err := authz.FromContext(r.Context()); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.imageCropper == nil {
		writeJSON(w, s.logger, http.StatusOK, gen.ImageVersions{Addresses: map[string]int64{}, Works: map[string]int64{}, People: map[string]int64{}})
		return
	}
	versions, err := s.imageCropper.Versions(r.Context())
	if s.cropProblem(w, err) {
		return
	}
	out := gen.ImageVersions{Addresses: versions.Addresses, Works: map[string]int64{}, People: map[string]int64{}}
	for id, version := range versions.Works {
		out.Works[strconv.FormatInt(id, 10)] = version
	}
	for id, version := range versions.People {
		out.People[strconv.FormatInt(id, 10)] = version
	}
	if out.Addresses == nil {
		out.Addresses = map[string]int64{}
	}
	writeJSON(w, s.logger, http.StatusOK, out)
}
