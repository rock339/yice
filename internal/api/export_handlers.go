package api

import (
	"net/http"
	"time"

	"yice/internal/export"
	"yice/internal/store"
)

func exportHeaders(w http.ResponseWriter, contentType, filename string) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "no-store")
}

func (s *Server) finishExport(r *http.Request, info *AuthInfo, action, detail string, err error) {
	if err == nil {
		s.audit(r, info, action, "user", info.User.ID, "success", "", detail)
		return
	}
	s.Logger.Printf("request_id=%s method=%s path=%s %s failed: %v", requestIDFrom(r), r.Method, r.URL.Path, action, err)
	s.audit(r, info, action, "user", info.User.ID, "failure", "export_failed", detail)
}

func (s *Server) handleExportJSON(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	includeDeleted := r.URL.Query().Get("include_deleted") == "1" || r.URL.Query().Get("include_deleted") == "true"
	exportHeaders(w, "application/json; charset=utf-8", "yice-export.json")
	err := export.WriteJSON(r.Context(), s.Store, info.User.ID, includeDeleted, w)
	s.finishExport(r, info, "export.json", "", err)
}

func (s *Server) handleExportLedgerCSV(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	exportHeaders(w, "text/csv; charset=utf-8", "ledger_entries.csv")
	err := export.WriteLedgerCSV(r.Context(), s.Store, info.User.ID, w)
	s.finishExport(r, info, "export.ledger_csv", "", err)
}

func (s *Server) handleExportSubscriptionsCSV(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	exportHeaders(w, "text/csv; charset=utf-8", "subscriptions.csv")
	err := export.WriteSubscriptionsCSV(r.Context(), s.Store, info.User.ID, w)
	s.finishExport(r, info, "export.subscriptions_csv", "", err)
}

func (s *Server) handleExportTodosCSV(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	exportHeaders(w, "text/csv; charset=utf-8", "todos.csv")
	err := export.WriteTodosCSV(r.Context(), s.Store, info.User.ID, w)
	s.finishExport(r, info, "export.todos_csv", "", err)
}

func (s *Server) handleExportICAL(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	now := time.Now()
	from := r.URL.Query().Get("from")
	to := r.URL.Query().Get("to")
	if from == "" {
		from = time.Date(now.Year(), 1, 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	}
	if to == "" {
		to = time.Date(now.Year(), 12, 31, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	}
	// Validate early so errors return JSON rather than corrupted ics.
	fromT, err := time.Parse("2006-01-02", from)
	if err != nil {
		validationFailed(w, r, "from", "from must be YYYY-MM-DD")
		return
	}
	toT, err := time.Parse("2006-01-02", to)
	if err != nil {
		validationFailed(w, r, "to", "to must be YYYY-MM-DD")
		return
	}
	if toT.Before(fromT) {
		validationFailed(w, r, "to", "to must not be before from")
		return
	}
	if toT.Sub(fromT) > 731*24*time.Hour {
		validationFailed(w, r, "to", "ical range must not exceed 2 years")
		return
	}
	exportHeaders(w, "text/calendar; charset=utf-8", "yice-"+from+"_"+to+".ics")
	err = export.WriteICS(r.Context(), s.Store, info.User.ID, from, to, w)
	s.finishExport(r, info, "export.ical", from+".."+to, err)
}

var _ = store.Now
