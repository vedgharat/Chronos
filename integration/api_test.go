package integration

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"chronos/fixtures"
	"chronos/internal/api"
	"chronos/internal/auth"
	"chronos/internal/integrity"
	"chronos/internal/investigation"
	"chronos/internal/jobs"
	"chronos/internal/persistence"
	"chronos/internal/storage"
)

func TestAPIAuthorizationAndSignedExport(t *testing.T) {
	db := testDatabase(t)
	ctx := t.Context()
	workspace(t, db, "default")
	workspace(t, db, "private")
	root := t.TempDir()
	vault, err := storage.Open(filepath.Join(root, "vault"))
	require(t, err)
	defer vault.Close()
	exports, err := storage.Open(filepath.Join(root, "exports"))
	require(t, err)
	defer exports.Close()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	require(t, err)
	queue, err := jobs.New(db, vault, exports, key, root, true)
	require(t, err)
	require(t, queue.Client.Start(ctx))
	t.Cleanup(func() { _ = queue.Client.Stop(ctx) })
	const origin = "http://127.0.0.1:8080"
	enrollment := auth.RandomToken()
	_, handler, err := api.New(db, queue, api.Options{Origin: origin, EnrollmentToken: enrollment})
	require(t, err)
	call := func(method, path, token, ws, suffix string, body []byte, code int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, origin+path, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Chronos-CLI", "1")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if ws != "" {
			r.Header.Set("X-Chronos-Workspace", ws)
		}
		if suffix != "" {
			r.Header.Set("X-Chronos-Locator", suffix)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s returned %d, expected %d: %s", method, path, w.Code, code, w.Body)
		}
		if w.Header().Get("X-Request-ID") == "" {
			t.Fatal("missing request ID")
		}
		return w
	}
	call(http.MethodGet, "/api/v1/evidence", "", "", "", nil, 401)
	password := auth.RandomToken()
	enroll, _ := json.Marshal(map[string]string{"token": enrollment, "name": "operator", "password": password})
	w := call(http.MethodPost, "/api/v1/session/enroll", "", "", "", enroll, 200)
	token := w.Header().Get("X-Chronos-Session")
	if len(token) != 64 {
		t.Fatal("missing CLI session")
	}
	call(http.MethodPost, "/api/v1/session/enroll", "", "", "", enroll, 409)
	call(http.MethodGet, "/api/v1/evidence", token, "private", "", nil, 404)
	otherID := jobs.ID()
	queuedArtifact(t, db, "private", otherID, []byte("{}"))
	call(http.MethodGet, "/api/v1/evidence/"+otherID, token, "default", "", nil, 404)
	call(http.MethodGet, "/api/v1/state?revision=99", token, "default", "", nil, 400)
	call(http.MethodGet, "/api/v1/timeline?from=2000-01-01T00:00:00Z&to=2026-01-01T00:00:00Z", token, "default", "", nil, 400)

	var identity auth.Identity
	require(t, json.Unmarshal(w.Body.Bytes(), &identity))
	cross := httptest.NewRequest(http.MethodPost, origin+"/api/v1/imports", bytes.NewReader([]byte("{}")))
	cross.AddCookie(&http.Cookie{Name: "chronos_session", Value: token})
	cross.Header.Set("Origin", "http://unrelated.invalid")
	cross.Header.Set("X-Chronos-CSRF", identity.CSRF)
	mismatch := httptest.NewRecorder()
	handler.ServeHTTP(mismatch, cross)
	if mismatch.Code != 403 {
		t.Fatalf("cross-origin request returned %d", mismatch.Code)
	}

	createAnalyst, _ := json.Marshal(map[string]string{"role": "analyst", "name": "reviewer", "password": password})
	call(http.MethodPost, "/api/v1/members", token, "default", "", createAnalyst, 201)
	login, _ := json.Marshal(map[string]string{"name": "reviewer", "password": password})
	analyst := call(http.MethodPost, "/api/v1/session", "", "", "", login, 200).Header().Get("X-Chronos-Session")
	call(http.MethodPost, "/api/v1/imports", analyst, "default", "sample.json", []byte("{}"), 403)
	call(http.MethodGet, "/api/v1/audit", analyst, "default", "", nil, 403)

	waitArtifact := func(raw []byte, name string) persistence.Artifact {
		t.Helper()
		w := call(http.MethodPost, "/api/v1/imports", token, "default", name, raw, 202)
		var a persistence.Artifact
		require(t, json.Unmarshal(w.Body.Bytes(), &a))
		deadline := time.Now().Add(8 * time.Second)
		for a.Status == "queued" && time.Now().Before(deadline) {
			time.Sleep(50 * time.Millisecond)
			w = call(http.MethodGet, "/api/v1/imports/"+a.ID, token, "default", "", nil, 200)
			require(t, json.Unmarshal(w.Body.Bytes(), &a))
		}
		return a
	}
	bad := waitArtifact([]byte("{"), "malformed.json")
	if bad.Status != "failed" || bad.Summary == nil || bad.Summary.Projection != "none" {
		t.Fatalf("unexpected malformed import outcome %s", bad.Status)
	}
	raw, err := fixtures.Files.ReadFile("01-base-config.json")
	require(t, err)
	a := waitArtifact(raw, "base-config.json")
	if a.Status != "completed" || a.Summary == nil || a.Summary.Accepted == 0 {
		t.Fatalf("configuration import did not complete: %s", a.Status)
	}
	call(http.MethodGet, "/api/v1/evidence/"+a.ID+"/original", analyst, "default", "", nil, 403)
	data := call(http.MethodGet, "/api/v1/evidence/"+a.ID+"/original", token, "default", "", nil, 200).Body.Bytes()
	if !bytes.Equal(data, raw) {
		t.Fatal("downloaded original differs from uploaded bytes")
	}
	const at = "2026-01-15T11:00:00Z"
	call(http.MethodGet, "/api/v1/state?at="+at, token, "default", "", nil, 200)
	call(http.MethodGet, "/api/v1/topology?at="+at, token, "default", "", nil, 200)
	timeline := call(http.MethodGet, "/api/v1/timeline?at="+at+"&activity=all", analyst, "default", "", nil, 200)
	var feed struct {
		Items      []json.RawMessage              `json:"items"`
		Activities []persistence.TimelineActivity `json:"activities"`
	}
	require(t, json.Unmarshal(timeline.Body.Bytes(), &feed))
	if len(feed.Items) == 0 || len(feed.Activities) == 0 || feed.Activities[0].Finding == nil ||
		feed.Activities[0].Finding.Evaluation != "recorded" {
		t.Fatalf("historical feed did not distinguish recorded evaluations from source records: %+v", feed)
	}
	call(http.MethodGet, "/api/v1/timeline?at="+at+"&activity=rule_evaluation&kind=audit", analyst, "default", "", nil, 400)
	call(http.MethodPost, "/api/v1/comparisons", token, "default", "", []byte(`{"before":{"at":"2026-01-15T09:00:00Z"},"after":{"at":"`+at+`"}}`), 200)
	draft := []byte(`{"title":"Synthetic review","selection":{"at":"` + at + `"},"artifactIds":["` + a.ID + `"]}`)
	var c investigation.Case
	require(t, json.Unmarshal(call(http.MethodPost, "/api/v1/investigations", token, "default", "", draft, 201).Body.Bytes(), &c))
	path := "/api/v1/investigations/" + c.ID + "/exports"
	var e persistence.Export
	require(t, json.Unmarshal(call(http.MethodPost, path, token, "default", "", []byte("{}"), 202).Body.Bytes(), &e))
	path = "/api/v1/exports/" + e.ID
	deadline := time.Now().Add(8 * time.Second)
	for e.Status == "queued" && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		require(t, json.Unmarshal(call(http.MethodGet, path, token, "default", "", nil, 200).Body.Bytes(), &e))
	}
	if e.Status != "completed" {
		t.Fatalf("bundle did not complete: %s %s", e.Status, e.Error)
	}
	call(http.MethodGet, path+"/bundle", analyst, "default", "", nil, 403)
	bundle := call(http.MethodGet, path+"/bundle", token, "default", "", nil, 200).Body.Bytes()
	verified, err := integrity.VerifyTar(ctx, bytes.NewReader(bundle), pub)
	require(t, err)
	if !verified.Valid || verified.InvestigationID != c.ID || verified.VerifiedEntries < 3 {
		t.Fatal("incomplete verified bundle")
	}
}
