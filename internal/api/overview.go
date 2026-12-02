package api

import (
	"net/http"
	"time"

	"chronos/internal/analysis"
	"chronos/internal/domain"
	"chronos/internal/persistence"
)

type overviewData struct {
	At                   time.Time              `json:"at"`
	Revision             int64                  `json:"revision"`
	Accounts             int                    `json:"accounts"`
	Resources            int                    `json:"resources"`
	Artifacts            int                    `json:"artifacts"`
	Verified             int                    `json:"verified"`
	Findings             int                    `json:"findings"`
	UnknownFindings      int                    `json:"unknownFindings"`
	ActiveInvestigations int                    `json:"activeInvestigations"`
	Coverage             []domain.CoverageState `json:"coverage"`
	RecentImports        []persistence.Artifact `json:"recentImports"`
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	sel, err := selection(r)
	if err != nil {
		problem(w, r, 400, err.Error())
		return
	}
	ws := workspaceFrom(r).ID
	snapshot, err := s.completeSnapshot(r, ws, sel)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	o := overviewData{At: snapshot.At, Revision: snapshot.Revision, Resources: len(snapshot.Resources), Coverage: snapshot.Coverage}
	for _, f := range analysis.Findings(snapshot) {
		switch f.Outcome {
		case "fail":
			o.Findings++
		case "unknown":
			o.UnknownFindings++
		}
	}
	err = s.db.Pool.QueryRow(r.Context(), `SELECT
		(SELECT count(DISTINCT account) FROM evidence_records WHERE workspace=$1 AND revision<=$2 AND account<>''),
		(SELECT count(*) FROM artifacts WHERE workspace=$1),
		(SELECT count(*) FROM artifacts WHERE workspace=$1 AND integrity='verified'),
		(SELECT count(*) FROM investigations WHERE workspace=$1 AND status='open')`, ws, snapshot.Revision).
		Scan(&o.Accounts, &o.Artifacts, &o.Verified, &o.ActiveInvestigations)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	items, err := s.db.Artifacts(r.Context(), ws, "", 5)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	o.RecentImports = page(items, "").Items
	jsonResponse(w, 200, o)
}
