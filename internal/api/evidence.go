package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"unicode"

	"chronos/internal/jobs"
	"chronos/internal/persistence"
	"chronos/internal/storage"
)

func listCursor(r *http.Request) (string, error) {
	c := r.URL.Query().Get("cursor")
	if c != "" && !hexID.MatchString(c) {
		return "", errors.New("invalid cursor")
	}
	return c, nil
}
func (s *Server) artifacts(w http.ResponseWriter, r *http.Request) {
	limit, err := pageLimit(r, 200)
	cursor, cErr := listCursor(r)
	if err != nil || cErr != nil {
		problem(w, r, 400, "invalid pagination")
		return
	}
	items, err := s.db.Artifacts(r.Context(), workspaceFrom(r).ID, cursor, limit+1)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	jsonResponse(w, 200, pageBy(items, limit, func(a persistence.Artifact) string { return a.ID }))
}
func (s *Server) artifact(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	a, err := s.db.Artifact(r.Context(), workspaceFrom(r).ID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	jobStatus := ""
	if a.Status == "queued" {
		jobStatus = s.jobs.JobState(r.Context(), a.JobID)
		if jobStatus == "discarded" {
			a.Status = "failed"
			a.Error = "job retry limit reached"
			a.Summary = &persistence.Summary{Projection: "none"}
		}
	}
	jsonResponse(w, 200, struct {
		persistence.Artifact
		JobStatus string `json:"jobStatus,omitempty"`
	}{a, jobStatus})
}
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	locator := strings.TrimSpace(r.Header.Get("X-Chronos-Locator"))
	if locator == "" {
		locator = "upload.json"
	}
	if len(locator) > 160 || locator == "." || locator == ".." || strings.ContainsAny(locator, "/\\") || strings.IndexFunc(locator, unicode.IsControl) >= 0 {
		problem(w, r, 400, "use a plain evidence filename")
		return
	}
	if r.ContentLength > jobs.MaxUpload {
		problem(w, r, 413, "evidence exceeds 32 MiB")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, jobs.MaxUpload)
	var input io.Reader = r.Body
	if workspaceFrom(r).Demo {
		b, err := io.ReadAll(io.LimitReader(r.Body, 256<<10+1))
		if err != nil || !s.options.DemoFiles[sha256.Sum256(b)] {
			problem(w, r, 403, "the demonstration accepts the bundled synthetic evidence")
			return
		}
		input = bytes.NewReader(b)
	}
	a, err := s.jobs.Submit(r.Context(), workspaceFrom(r).ID, actor(r), locator, input)
	var over *http.MaxBytesError
	if errors.As(err, &over) || errors.Is(err, storage.ErrTooLarge) {
		problem(w, r, 413, "evidence exceeds 32 MiB")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/imports/"+a.ID)
	jsonResponse(w, 202, a)
}
func (s *Server) cancelImport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.jobs.Cancel(r.Context(), workspaceFrom(r).ID, id, actor(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(204)
}
func (s *Server) occurrences(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	limit, err := pageLimit(r, 200)
	cursor := r.URL.Query().Get("cursor")
	if len(cursor) > 160 || err != nil {
		problem(w, r, 400, "invalid pagination")
		return
	}
	ws := workspaceFrom(r).ID
	if _, err := s.db.Artifact(r.Context(), ws, id); err != nil {
		s.fail(w, r, err)
		return
	}
	items, err := s.db.Occurrences(r.Context(), ws, id, cursor, limit+1)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	jsonResponse(w, 200, pageBy(items, limit, func(o persistence.Occurrence) string { return o.Locator }))
}
func (s *Server) original(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	a, err := s.db.Artifact(r.Context(), workspaceFrom(r).ID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	name := a.ID + ".json"
	if a.Encoding == "gzip" {
		name += ".gz"
	}
	s.download(w, r, s.jobs.Vault, a.Hash, a.Size, name, "artifact.download", a.ID, "application/octet-stream")
}
func (s *Server) verifyEvidence(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	job, err := s.jobs.SubmitVerify(r.Context(), workspaceFrom(r).ID, id, actor(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	jsonResponse(w, 202, map[string]any{"jobId": job, "status": "queued"})
}
func (s *Server) download(w http.ResponseWriter, r *http.Request, vault *storage.Vault, hash string, size int64, name, action, id, mime string) {
	file, err := vault.Open(hash)
	if errors.Is(err, os.ErrNotExist) {
		s.fail(w, r, jobs.ErrUnavailable)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() != size {
		s.fail(w, r, jobs.ErrUnavailable)
		return
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(file, size+1)); err != nil || hex.EncodeToString(h.Sum(nil)) != hash {
		s.fail(w, r, jobs.ErrUnavailable)
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		s.fail(w, r, err)
		return
	}
	// Fail closed when the authorization decision cannot be recorded.
	if err := s.db.Audit(r.Context(), workspaceFrom(r).ID, actor(r), action, id); err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Content-SHA256", hash)
	http.ServeContent(w, r, name, info.ModTime(), file)
}
func (s *Server) auditLog(w http.ResponseWriter, r *http.Request) {
	limit, err := pageLimit(r, 200)
	cursor, curErr := integerCursor(r)
	if err != nil || curErr != nil {
		problem(w, r, 400, "invalid pagination")
		return
	}
	items, err := s.db.AuditEntries(r.Context(), workspaceFrom(r).ID, cursor, limit+1)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	jsonResponse(w, 200, pageBy(items, limit, func(i persistence.AuditEntry) string { return strconv.FormatInt(i.ID, 10) }))
}
