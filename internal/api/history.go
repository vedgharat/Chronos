package api

import (
	"encoding/base64"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"chronos/internal/analysis"
	"chronos/internal/domain"
	"chronos/internal/persistence"
	"chronos/internal/topology"
	"github.com/go-chi/chi/v5"
)

var hexID = regexp.MustCompile(`^[a-f0-9]{32,64}$`)
var accountPattern = regexp.MustCompile(`^[0-9]{12}$`)
var regionPattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)
var typePattern = regexp.MustCompile(`^[A-Za-z0-9:._-]{1,100}$`)

const analysisLimit = 1200

type pageData[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"nextCursor,omitempty"`
	Revision   *int64 `json:"revision,omitempty"`
}

func page[T any](items []T, cursor string) pageData[T] {
	if items == nil {
		items = []T{}
	}
	return pageData[T]{Items: items, NextCursor: cursor}
}

func pageLimit(r *http.Request, max int) (int, error) {
	value := r.URL.Query().Get("limit")
	if value == "" {
		return min(100, max), nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 || n > max {
		return 0, errors.New("limit is out of range")
	}
	return n, nil
}
func pageBy[T any](items []T, limit int, key func(T) string) pageData[T] {
	var next string
	if len(items) > limit {
		items = items[:limit]
		next = key(items[len(items)-1])
	}
	return page(items, next)
}

func parseTime(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.Year() < 1970 || t.Year() > 9999 {
		return time.Time{}, errors.New("expected an RFC 3339 timestamp between 1970 and 9999")
	}
	return t.UTC().Truncate(time.Microsecond), nil
}
func selection(r *http.Request) (domain.Selection, error) {
	q := r.URL.Query()
	s := domain.Selection{At: time.Now().UTC(), Scope: domain.Scope{Account: q.Get("account"), Region: q.Get("region"), Type: q.Get("type")}}
	if value := q.Get("at"); value != "" {
		t, err := parseTime(value)
		if err != nil {
			return s, err
		}
		s.At = t
	}
	if value := q.Get("knownAt"); value != "" {
		t, err := parseTime(value)
		if err != nil {
			return s, err
		}
		s.KnownAt = &t
	}
	if value := q.Get("revision"); value != "" {
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return s, persistence.ErrRevision
		}
		s.Revision = &n
	}
	return s, validateSelection(s)
}
func validateSelection(s domain.Selection) error {
	if s.At.Year() < 1970 || s.At.Year() > 9999 || s.KnownAt != nil && (s.KnownAt.Year() < 1970 || s.KnownAt.Year() > 9999) {
		return errors.New("timestamp is out of range")
	}
	if s.Revision != nil && (*s.Revision < 0 || s.KnownAt != nil) {
		return persistence.ErrRevision
	}
	if s.Scope.Account != "" && !accountPattern.MatchString(s.Scope.Account) ||
		s.Scope.Region != "" && !regionPattern.MatchString(s.Scope.Region) ||
		s.Scope.Type != "" && !typePattern.MatchString(s.Scope.Type) {
		return errors.New("invalid resource scope")
	}
	return nil
}
func pathID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := chi.URLParam(r, "id")
	if !hexID.MatchString(id) {
		problem(w, r, 404, "record not found")
		return "", false
	}
	return id, true
}

func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	sel, err := selection(r)
	if err != nil {
		problem(w, r, 400, err.Error())
		return
	}
	limit, err := pageLimit(r, 500)
	cursor := r.URL.Query().Get("cursor")
	if err != nil || cursor != "" && !hexID.MatchString(cursor) {
		problem(w, r, 400, "invalid state pagination")
		return
	}
	snapshot, err := s.db.Snapshot(r.Context(), workspaceFrom(r).ID, sel, cursor, "", limit+1)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	next := pageBy(snapshot.Resources, limit, func(r domain.ResourceState) string { return r.ID })
	snapshot.Resources = next.Items
	jsonResponse(w, 200, struct {
		domain.Snapshot
		NextCursor string `json:"nextCursor,omitempty"`
	}{snapshot, next.NextCursor})
}
func (s *Server) resource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	sel, err := selection(r)
	if err != nil {
		problem(w, r, 400, err.Error())
		return
	}
	snap, err := s.db.Snapshot(r.Context(), workspaceFrom(r).ID, sel, "", id, 1)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(snap.Resources) == 0 {
		s.fail(w, r, persistence.ErrNotFound)
		return
	}
	jsonResponse(w, 200, snap.Resources[0])
}
func (s *Server) topology(w http.ResponseWriter, r *http.Request) {
	sel, err := selection(r)
	if err != nil {
		problem(w, r, 400, err.Error())
		return
	}
	snap, err := s.db.Snapshot(r.Context(), workspaceFrom(r).ID, sel, "", "", 401)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	graph := topology.Build(snap, 400)
	graph.Truncated = graph.Truncated || len(snap.Resources) > 400
	jsonResponse(w, 200, graph)
}

func (s *Server) accounts(w http.ResponseWriter, r *http.Request) {
	items, err := s.db.Accounts(r.Context(), workspaceFrom(r).ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	jsonResponse(w, 200, page(items, ""))
}
func integerCursor(r *http.Request) (int64, error) {
	cursor := r.URL.Query().Get("cursor")
	if cursor == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(cursor, 10, 64)
	if err != nil || n < 1 {
		return 0, errors.New("invalid cursor")
	}
	return n, nil
}
func (s *Server) revisions(w http.ResponseWriter, r *http.Request) {
	limit, err := pageLimit(r, 200)
	cursor, curErr := integerCursor(r)
	if err != nil || curErr != nil {
		problem(w, r, 400, "invalid pagination")
		return
	}
	items, err := s.db.Revisions(r.Context(), workspaceFrom(r).ID, cursor, limit+1)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	jsonResponse(w, 200, pageBy(items, limit, func(i persistence.Revision) string { return strconv.FormatInt(i.Revision, 10) }))
}

func encodeEventCursor(event domain.Record) string {
	return base64.RawURLEncoding.EncodeToString([]byte(event.ObservedAt.UTC().Format(time.RFC3339Nano) + "|" + event.ID))
}
func decodeEventCursor(value string) (*time.Time, string, error) {
	if value == "" {
		return nil, "", nil
	}
	if len(value) > 160 {
		return nil, "", errors.New("invalid timeline cursor")
	}
	b, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return nil, "", err
	}
	at, id, ok := strings.Cut(string(b), "|")
	if !ok || !hexID.MatchString(id) {
		return nil, "", errors.New("invalid timeline cursor")
	}
	t, err := parseTime(at)
	return &t, id, err
}
func eventFilter(r *http.Request, sel domain.Selection, history bool) (persistence.EventFilter, error) {
	q := r.URL.Query()
	f := persistence.EventFilter{From: sel.At.Add(-24 * time.Hour), To: sel.At, Scope: sel.Scope,
		Kind: q.Get("kind"), Actor: q.Get("actor"), Search: q.Get("search"), Resource: q.Get("resource")}
	if history {
		f.From = time.Unix(0, 0).UTC()
	}
	for _, bound := range []struct {
		param string
		value *time.Time
	}{{"from", &f.From}, {"to", &f.To}} {
		if v := q.Get(bound.param); v != "" {
			t, err := parseTime(v)
			if err != nil {
				return f, err
			}
			*bound.value = t
		}
	}
	switch f.Kind {
	case "", "audit", "configuration", "deletion", "coverage", "unsupported":
	default:
		return f, errors.New("invalid event category")
	}
	if f.To.Before(f.From) || (!history && f.To.Sub(f.From) > 366*24*time.Hour) {
		return f, errors.New("choose a timeline range of at most 366 days")
	}
	if len(f.Actor) > 128 || len(f.Search) > 128 || f.Resource != "" && !hexID.MatchString(f.Resource) {
		return f, errors.New("invalid timeline filter")
	}
	var err error
	f.BeforeTime, f.BeforeID, err = decodeEventCursor(q.Get("cursor"))
	return f, err
}
func (s *Server) timeline(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/events") {
		s.events(w, r, "", "audit", false)
		return
	}
	s.events(w, r, "", "", true)
}
func (s *Server) history(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	s.events(w, r, id, "", false)
}
func (s *Server) events(w http.ResponseWriter, r *http.Request, resource, kind string, timeline bool) {
	sel, err := selection(r)
	if err != nil {
		problem(w, r, 400, err.Error())
		return
	}
	limit, err := pageLimit(r, 300)
	if err != nil {
		problem(w, r, 400, err.Error())
		return
	}
	f, err := eventFilter(r, sel, resource != "")
	if err != nil {
		problem(w, r, 400, err.Error())
		return
	}
	if resource != "" {
		f.Resource = resource
	}
	if kind != "" {
		f.Kind = kind
	}
	activity := ""
	if timeline {
		activity = r.URL.Query().Get("activity")
	}
	switch activity {
	case "", "all":
	case "rule_evaluation", "evidence_ingestion", "investigator_annotation":
		if f.Kind != "" {
			problem(w, r, 400, "choose a source category or an activity category")
			return
		}
	default:
		problem(w, r, 400, "invalid timeline activity category")
		return
	}
	ws := workspaceFrom(r).ID
	revision, err := s.db.Resolve(r.Context(), ws, sel)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var items []domain.Record
	if activity == "" || activity == "all" {
		items, err = s.db.Events(r.Context(), ws, revision, f, limit+1)
		if err != nil {
			s.fail(w, r, err)
			return
		}
	}
	result := pageBy(items, limit, encodeEventCursor)
	result.Revision = &revision
	if activity != "" && f.Kind == "" && f.BeforeTime == nil {
		entries, truncated, err := s.db.TimelineActivities(r.Context(), ws, revision, persistence.ActivityFilter{
			Events: f, Category: activity, KnownAt: sel.KnownAt, RevisionPinned: sel.Revision != nil,
		}, limit)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		jsonResponse(w, 200, struct {
			pageData[domain.Record]
			Activities          []persistence.TimelineActivity `json:"activities"`
			ActivitiesTruncated bool                           `json:"activitiesTruncated"`
		}{result, entries, truncated})
		return
	}
	jsonResponse(w, 200, result)
}
func (s *Server) event(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	sel, err := selection(r)
	if err != nil {
		problem(w, r, 400, err.Error())
		return
	}
	ws := workspaceFrom(r).ID
	rev, err := s.db.Resolve(r.Context(), ws, sel)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	record, err := s.db.Record(r.Context(), ws, id, rev)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	jsonResponse(w, 200, record)
}
func (s *Server) correlations(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	sel, err := selection(r)
	if err != nil {
		problem(w, r, 400, err.Error())
		return
	}
	ws := workspaceFrom(r).ID
	snap, err := s.db.Snapshot(r.Context(), ws, sel, "", id, 1)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(snap.Resources) == 0 {
		s.fail(w, r, persistence.ErrNotFound)
		return
	}
	items, err := s.related(r, ws, snap.Revision, snap.Resources[0])
	if err != nil {
		s.fail(w, r, err)
		return
	}
	jsonResponse(w, 200, page(items, ""))
}
func (s *Server) related(r *http.Request, ws string, revision int64, state domain.ResourceState) ([]analysis.Association, error) {
	if state.ObservedAt.IsZero() {
		return nil, nil
	}
	from := state.ObservedAt.Add(-24 * time.Hour)
	if state.PreviousAt != nil && state.PreviousAt.After(from) {
		from = *state.PreviousAt
	}
	items, err := s.db.Events(r.Context(), ws, revision, persistence.EventFilter{
		From: from, To: state.ObservedAt, Kind: "audit", Resource: state.Key.Key(),
	}, 501)
	if err != nil {
		return nil, err
	}
	if len(items) > 500 {
		return nil, persistence.ErrLimit
	}
	linked, err := s.db.AuditBySourceID(r.Context(), ws, revision, state.RelatedEvents)
	if err != nil {
		return nil, err
	}
	present := make(map[string]bool, len(items))
	for _, item := range items {
		present[item.ID] = true
	}
	for _, item := range linked {
		if !present[item.ID] {
			items = append(items, item)
		}
	}
	return analysis.Correlate(state, items), nil
}
func (s *Server) completeSnapshot(r *http.Request, ws string, sel domain.Selection) (domain.Snapshot, error) {
	snap, err := s.db.Snapshot(r.Context(), ws, sel, "", "", analysisLimit+1)
	if len(snap.Resources) > analysisLimit {
		return domain.Snapshot{}, persistence.ErrLimit
	}
	return snap, err
}
func (s *Server) comparison(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Before domain.Selection `json:"before"`
		After  domain.Selection `json:"after"`
	}
	if !decode(w, r, &input) {
		return
	}
	for _, sel := range []domain.Selection{input.Before, input.After} {
		if err := validateSelection(sel); err != nil {
			problem(w, r, 400, err.Error())
			return
		}
	}
	ws := workspaceFrom(r).ID
	if err := s.pinLatest(r, ws, &input.Before, &input.After); err != nil {
		s.fail(w, r, err)
		return
	}
	before, err := s.completeSnapshot(r, ws, input.Before)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	after, err := s.completeSnapshot(r, ws, input.After)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	jsonResponse(w, 200, analysis.Compare(before, after))
}
func (s *Server) pinLatest(r *http.Request, ws string, selections ...*domain.Selection) error {
	for _, sel := range selections {
		if sel.Revision == nil && sel.KnownAt == nil {
			revision, err := s.db.Resolve(r.Context(), ws, domain.Selection{})
			if err != nil {
				return err
			}
			for _, pending := range selections {
				if pending.Revision == nil && pending.KnownAt == nil {
					pending.Revision = &revision
				}
			}
			break
		}
	}
	return nil
}
func (s *Server) findings(w http.ResponseWriter, r *http.Request) {
	sel, err := selection(r)
	if err != nil {
		problem(w, r, 400, err.Error())
		return
	}
	snap, err := s.completeSnapshot(r, workspaceFrom(r).ID, sel)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	result := page(analysis.Findings(snap), "")
	result.Revision = &snap.Revision
	jsonResponse(w, 200, result)
}
func (s *Server) finding(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sel, err := selection(r)
	if err != nil || len(id) > 160 {
		problem(w, r, 400, "invalid finding request")
		return
	}
	snap, err := s.completeSnapshot(r, workspaceFrom(r).ID, sel)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, finding := range analysis.Findings(snap) {
		if finding.ID == id {
			jsonResponse(w, 200, finding)
			return
		}
	}
	s.fail(w, r, persistence.ErrNotFound)
}
func (s *Server) coverage(w http.ResponseWriter, r *http.Request) {
	sel, err := selection(r)
	if err != nil {
		problem(w, r, 400, err.Error())
		return
	}
	snap, err := s.db.Snapshot(r.Context(), workspaceFrom(r).ID, sel, "", "", 1)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	result := page(snap.Coverage, "")
	result.Revision = &snap.Revision
	jsonResponse(w, 200, result)
}
