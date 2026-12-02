package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"chronos/internal/analysis"
	"chronos/internal/domain"
	"chronos/internal/investigation"
	"chronos/internal/jobs"
	"chronos/internal/persistence"
)

func (s *Server) cases(w http.ResponseWriter, r *http.Request) {
	limit, err := pageLimit(r, 200)
	cursor, cErr := listCursor(r)
	if err != nil || cErr != nil {
		problem(w, r, 400, "invalid pagination")
		return
	}
	items, err := s.db.Cases(r.Context(), workspaceFrom(r).ID, cursor, limit+1)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	jsonResponse(w, 200, pageBy(items, limit, func(c investigation.Case) string { return c.ID }))
}
func (s *Server) caseDetails(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	c, err := s.db.Case(r.Context(), workspaceFrom(r).ID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	jsonResponse(w, 200, c)
}
func (s *Server) createCase(w http.ResponseWriter, r *http.Request) {
	var input investigation.Draft
	if !decode(w, r, &input) {
		return
	}
	s.saveCase(w, r, jobs.ID(), 0, input, 201)
}
func (s *Server) updateCase(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var input struct {
		investigation.Draft
		Version int64 `json:"version"`
	}
	if !decode(w, r, &input) {
		return
	}
	if input.Version < 1 {
		problem(w, r, 400, "a current case version is required")
		return
	}
	s.saveCase(w, r, id, input.Version, input.Draft, 200)
}
func (s *Server) saveCase(w http.ResponseWriter, r *http.Request, id string, version int64, input investigation.Draft, status int) {
	if err := input.Validate(); err != nil {
		problem(w, r, 400, err.Error())
		return
	}
	ws := workspaceFrom(r).ID
	if err := validateSelection(input.Selection); err != nil {
		problem(w, r, 400, err.Error())
		return
	}
	for _, comparison := range input.Comparisons {
		for _, sel := range []domain.Selection{comparison.Before, comparison.After} {
			if err := validateSelection(sel); err != nil {
				problem(w, r, 400, err.Error())
				return
			}
		}
	}
	selections := []*domain.Selection{&input.Selection}
	for i := range input.Comparisons {
		comparison := &input.Comparisons[i]
		selections = append(selections, &comparison.Before, &comparison.After)
	}
	if err := s.pinLatest(r, ws, selections...); err != nil {
		s.fail(w, r, err)
		return
	}
	for _, sel := range selections {
		rev, err := s.db.Resolve(r.Context(), ws, *sel)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		sel.At = sel.At.UTC()
		sel.KnownAt = nil
		sel.Revision = &rev
	}
	rev := *input.Selection.Revision
	if input.From != nil {
		from := input.From.UTC()
		if from.Year() < 1970 || input.Selection.At.Sub(from) > 366*24*time.Hour {
			problem(w, r, 400, "case range cannot exceed 366 days")
			return
		}
		input.From = &from
	}
	for i := range input.Notes {
		input.Notes[i].At = input.Notes[i].At.UTC()
	}
	if err := s.checkReferences(r, ws, input, rev); err != nil {
		if errors.Is(err, persistence.ErrNotFound) {
			problem(w, r, 400, "one or more case selections are unavailable")
			return
		}
		s.fail(w, r, err)
		return
	}
	c, err := s.db.SaveCase(r.Context(), ws, id, actor(r), version, input)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	jsonResponse(w, status, c)
}
func (s *Server) checkReferences(r *http.Request, ws string, draft investigation.Draft, rev int64) error {
	for _, id := range draft.ArtifactIDs {
		if _, err := s.db.Artifact(r.Context(), ws, id); err != nil {
			return err
		}
	}
	for _, id := range draft.RecordIDs {
		if _, err := s.db.Record(r.Context(), ws, id, rev); err != nil {
			return err
		}
	}
	for _, id := range draft.ResourceIDs {
		snap, err := s.db.Snapshot(r.Context(), ws, draft.Selection, "", id, 1)
		if err != nil {
			return err
		}
		if len(snap.Resources) == 0 {
			return persistence.ErrNotFound
		}
	}
	if len(draft.FindingIDs) > 0 {
		snapshot, err := s.completeSnapshot(r, ws, draft.Selection)
		if err != nil {
			return err
		}
		findings := analysis.Findings(snapshot)
		for _, id := range draft.FindingIDs {
			if !slices.ContainsFunc(findings, func(f analysis.Finding) bool { return f.ID == id }) {
				return persistence.ErrNotFound
			}
		}
	}
	return nil
}
func (s *Server) caseExports(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	limit, err := pageLimit(r, 200)
	cursor, cErr := listCursor(r)
	if err != nil || cErr != nil {
		problem(w, r, 400, "invalid pagination")
		return
	}
	ws := workspaceFrom(r).ID
	if _, err := s.db.Case(r.Context(), ws, id); err != nil {
		s.fail(w, r, err)
		return
	}
	items, err := s.db.CaseExports(r.Context(), ws, id, cursor, limit+1)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	jsonResponse(w, 200, pageBy(items, limit, func(e persistence.Export) string { return e.ID }))
}
func (s *Server) createExport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if !decode(w, r, &struct{}{}) {
		return
	}
	ws := workspaceFrom(r).ID
	c, err := s.db.Case(r.Context(), ws, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	report, err := s.prepareReport(r, ws, c)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	data, err := json.Marshal(report)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(data) > maxReportBytes {
		s.fail(w, r, persistence.ErrLimit)
		return
	}
	e, err := s.jobs.SubmitExport(r.Context(), ws, actor(r), report)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/exports/"+e.ID)
	jsonResponse(w, 202, e)
}

const maxReportBytes = 8 << 20

type reportBudget int

func (budget *reportBudget) use(part any) error {
	b, err := json.Marshal(part)
	if err != nil {
		return err
	}
	*budget += reportBudget(len(b))
	if *budget > maxReportBytes {
		return persistence.ErrLimit
	}
	return nil
}

func (s *Server) prepareReport(r *http.Request, ws string, c investigation.Case) (investigation.Report, error) {
	report := investigation.Report{Case: c, ArtifactIDs: []string{}, Events: []domain.Record{}}
	snap, err := s.completeSnapshot(r, ws, c.Selection)
	if err != nil {
		return report, err
	}
	if len(c.ResourceIDs) > 0 {
		snap.Resources = slices.DeleteFunc(snap.Resources, func(r domain.ResourceState) bool { return !slices.Contains(c.ResourceIDs, r.ID) })
	}
	report.Snapshot = snap
	var budget reportBudget
	for _, part := range []any{c, snap} {
		if err := budget.use(part); err != nil {
			return report, err
		}
	}
	artifacts := make(map[string]bool)
	for _, id := range c.ArtifactIDs {
		artifacts[id] = true
	}
	add := func(refs []domain.Ref) {
		for _, ref := range refs {
			if ref.ArtifactID != "" {
				artifacts[ref.ArtifactID] = true
			}
		}
	}
	var correlations []analysis.Association
	for _, state := range snap.Resources {
		add(state.Evidence)
		if len(c.ResourceIDs) == 0 && len(snap.Resources) > 30 {
			continue
		}
		items, err := s.related(r, ws, snap.Revision, state)
		if err != nil {
			return report, err
		}
		for _, item := range items {
			if err := budget.use(item); err != nil {
				return report, err
			}
			add(item.Evidence)
		}
		correlations = append(correlations, items...)
	}
	for _, coverage := range snap.Coverage {
		add([]domain.Ref{coverage.Evidence})
		add(coverage.GapEvidence)
	}
	for _, id := range c.RecordIDs {
		event, err := s.db.Record(r.Context(), ws, id, snap.Revision)
		if err != nil {
			return report, err
		}
		if err := budget.use(event); err != nil {
			return report, err
		}
		report.Events = append(report.Events, event)
		add([]domain.Ref{event.Evidence})
	}
	if c.From != nil {
		events, err := s.db.Events(r.Context(), ws, snap.Revision, persistence.EventFilter{From: *c.From, To: snap.At, Scope: c.Selection.Scope}, 201)
		if err != nil {
			return report, err
		}
		if len(events) > 200 {
			return report, persistence.ErrLimit
		}
		for _, event := range events {
			if slices.Contains(c.RecordIDs, event.ID) {
				continue
			}
			if err := budget.use(event); err != nil {
				return report, err
			}
			report.Events = append(report.Events, event)
			add([]domain.Ref{event.Evidence})
		}
	}
	comparisons := make([]analysis.Comparison, 0, len(c.Comparisons))
	for _, comparison := range c.Comparisons {
		if err := s.pinLatest(r, ws, &comparison.Before, &comparison.After); err != nil {
			return report, err
		}
		before, err := s.completeSnapshot(r, ws, comparison.Before)
		if err != nil {
			return report, err
		}
		after, err := s.completeSnapshot(r, ws, comparison.After)
		if err != nil {
			return report, err
		}
		for _, state := range before.Resources {
			add(state.Evidence)
		}
		for _, state := range after.Resources {
			add(state.Evidence)
		}
		result := analysis.Compare(before, after)
		if err := budget.use(result); err != nil {
			return report, err
		}
		comparisons = append(comparisons, result)
	}
	if len(artifacts) == 0 || len(artifacts) > 100 {
		return report, persistence.ErrLimit
	}
	for id := range artifacts {
		report.ArtifactIDs = append(report.ArtifactIDs, id)
	}
	slices.Sort(report.ArtifactIDs)
	findings := analysis.Findings(snap)
	if len(c.FindingIDs) > 0 {
		findings = slices.DeleteFunc(findings, func(f analysis.Finding) bool { return !slices.Contains(c.FindingIDs, f.ID) })
	}
	if err := budget.use(findings); err != nil {
		return report, err
	}
	report.Findings, err = json.Marshal(findings)
	if err != nil {
		return report, err
	}
	report.Comparisons, err = json.Marshal(comparisons)
	if err != nil {
		return report, err
	}
	if correlations == nil {
		correlations = []analysis.Association{}
	}
	report.Associations, err = json.Marshal(correlations)
	return report, err
}
func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	e, err := s.db.Export(r.Context(), workspaceFrom(r).ID, id, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if e.Status == "queued" && s.jobs.JobState(r.Context(), e.JobID) == "discarded" {
		e.Status = "failed"
		e.Error = "job retry limit reached"
	}
	jsonResponse(w, 200, e)
}
func (s *Server) bundle(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	e, err := s.db.Export(r.Context(), workspaceFrom(r).ID, id, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if e.Status != "completed" || e.Size == nil {
		problem(w, r, 409, "the bundle is unavailable")
		return
	}
	s.download(w, r, s.jobs.Exports, e.Hash, *e.Size, "chronos-"+e.ID+".tar", "export.download", e.ID, "application/x-tar")
}
