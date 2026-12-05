// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package controllerapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strconv"
)

// uploadPath is the upload route's path with its id — UPLOAD_PATH
// (packages/matter-server/src/server/OtaUploadHandler.ts:15 at 0bd06f22).
var uploadPath = regexp.MustCompile(`^/ota-upload/([0-9a-f]{32})$`)

// OTAUploadHandler is the route POST /ota-upload/<upload_id> (decision 76,
// D5): the body of an upload initiate_ota_upload authorised, streamed into
// its staging file and stored as a local image — matterjs-server's
// OtaUploadHandler (OtaUploadHandler.ts:47-239 at 0bd06f22) in its status
// codes: 405 for another method, 503 once Shutdown began, 404 without an
// id, 400 with {error_code, message} for an id that is unknown, spent,
// expired or another client's and for an image that does not store, 413
// over the size bound (by Content-Length or as it streams; the connection
// is closed), 500 when the staging file cannot be written, 200 with the
// image's MatterSoftwareVersion. Without an OTA push (Services.OTA nil,
// --disable-ota) the route is not served: 404. The daemon mounts it at
// /ota-upload and /ota-upload/ behind the token, as every route.
func (s *Server) OTAUploadHandler() http.Handler {
	return http.HandlerFunc(s.serveOTAUpload)
}

func (s *Server) serveOTAUpload(w http.ResponseWriter, r *http.Request) {
	o := s.otaService()
	if o == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	closing := s.closing
	s.mu.Unlock()
	if closing {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Server is shutting down"})
		return
	}
	m := uploadPath.FindStringSubmatch(r.URL.Path)
	if m == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Upload id missing; request one via the initiate_ota_upload command"})
		return
	}
	id := m[1]
	path, perr := o.claim(id, r.RemoteAddr)
	if perr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error_code": perr.ErrorCode, "message": perr.Details})
		return
	}
	// The slot is free before the client learns the outcome
	// (OtaUploadHandler.ts:110-111): the answer is written after release.
	status, body := s.receiveUpload(w, r, o, id, path)
	o.release(id)
	if status != 0 {
		writeJSON(w, status, body)
	}
}

// receiveUpload streams the body into the staging file and stores it; it
// returns the answer, status 0 for none (the client went away).
func (s *Server) receiveUpload(w http.ResponseWriter, r *http.Request, o *otaService, id, path string) (status int, body any) {
	maxSize := o.cfg.MaxUploadSize
	tooLarge := map[string]any{"error": "Firmware image exceeds the " + strconv.FormatInt((maxSize+(1<<19))>>20, 10) + " MB limit"}
	if r.ContentLength > maxSize {
		w.Header().Set("Connection", "close")
		return http.StatusRequestEntityTooLarge, tooLarge
	}
	// O_EXCL: never through a file, or a link, someone else put there
	// first (OtaUploadHandler.ts:156).
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the staging file this server named after the id
	if err != nil {
		s.log.Warn("fabricserver.ota.upload_staging_failed", slog.String("upload_id", id), slog.Any("error", err))
		return http.StatusInternalServerError, map[string]any{"error": "Failed to store OTA image"}
	}
	_, err = io.CopyBuffer(writerOnly{f}, &lifeReader{r: http.MaxBytesReader(w, r.Body, maxSize), s: s}, make([]byte, 64<<10))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	var mbe *http.MaxBytesError
	switch {
	case errors.As(err, &mbe):
		return http.StatusRequestEntityTooLarge, tooLarge
	case errors.Is(err, errShuttingDown):
		return http.StatusServiceUnavailable, map[string]any{"error": "Server is shutting down"}
	case errors.As(err, new(*writeError)):
		s.log.Warn("fabricserver.ota.upload_staging_failed", slog.String("upload_id", id), slog.Any("error", err))
		return http.StatusInternalServerError, map[string]any{"error": "Failed to store OTA image"}
	case err != nil:
		s.log.Debug("fabricserver.ota.upload_aborted", slog.String("upload_id", id), slog.Any("error", err))
		return 0, nil
	}
	info, perr := o.complete(r.Context(), id)
	if perr != nil {
		return http.StatusBadRequest, map[string]any{"error_code": perr.ErrorCode, "message": perr.Details}
	}
	return http.StatusOK, info
}

// errShuttingDown ends an upload Shutdown cut short.
var errShuttingDown = errors.New("controllerapi: server shutting down")

// lifeReader ends a body's read once the server's life ended (Shutdown):
// an upload does not keep the teardown waiting (OtaUploadHandler.ts:88-96).
type lifeReader struct {
	r io.Reader
	s *Server
}

func (l *lifeReader) Read(p []byte) (int, error) {
	if l.s.life.Err() != nil {
		return 0, errShuttingDown
	}
	return l.r.Read(p)
}

// writeError marks a failed write of the staging file, as opposed to a
// failed read of the body.
type writeError struct{ err error }

func (e *writeError) Error() string { return e.err.Error() }
func (e *writeError) Unwrap() error { return e.err }

// writerOnly hides the file's ReadFrom, so io.CopyBuffer reads through
// lifeReader, and tells a failed write from a failed read.
type writerOnly struct{ f *os.File }

func (w writerOnly) Write(p []byte) (int, error) {
	n, err := w.f.Write(p)
	if err != nil {
		return n, &writeError{err}
	}
	return n, nil
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
