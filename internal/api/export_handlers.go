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

func (s *Server) handleExportJSON(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	includeDeleted := r.URL.Query().Get("include_deleted") == "1" || r.URL.Query().Get("include_deleted") == "true"
	s.audit(r, info, "export.json", "user", info.User.ID, "success", "", "")
	exportHeaders(w, "application/json; charset=utf-8", "yice-export.json")
	if err := export.WriteJSON(r.Context(), s.Store, info.User.ID, includeDeleted, w); err != nil {
		s.Logger.Printf("export json failed: %v", err)
	}
}

func (s *Server) handleExportLedgerCSV(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	s.audit(r, info, "export.ledger_csv", "user", info.User.ID, "success", "", "")
	exportHeaders(w, "text/csv; charset=utf-8", "ledger_entries.csv")
	if err := export.WriteLedgerCSV(r.Context(), s.Store, info.User.ID, w); err != nil {
		s.Logger.Printf("export ledger csv failed: %v", err)
	}
}

func (s *Server) handleExportSubscriptionsCSV(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	s.audit(r, info, "export.subscriptions_csv", "user", info.User.ID, "success", "", "")
	exportHeaders(w, "text/csv; charset=utf-8", "subscriptions.csv")
	if err := export.WriteSubscriptionsCSV(r.Context(), s.Store, info.User.ID, w); err != nil {
		s.Logger.Printf("export subscriptions csv failed: %v", err)
	}
}

func (s *Server) handleExportTodosCSV(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	s.audit(r, info, "export.todos_csv", "user", info.User.ID, "success", "", "")
	exportHeaders(w, "text/csv; charset=utf-8", "todos.csv")
	if err := export.WriteTodosCSV(r.Context(), s.Store, info.User.ID, w); err != nil {
		s.Logger.Printf("export todos csv failed: %v", err)
	}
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
		writeError(w, r, http.StatusBadRequest, "invalid_request", "from must be YYYY-MM-DD", nil)
		return
	}
	toT, err := time.Parse("2006-01-02", to)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "to must be YYYY-MM-DD", nil)
		return
	}
	if toT.Before(fromT) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "to must not be before from", nil)
		return
	}
	if toT.Sub(fromT) > 731*24*time.Hour {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "ical range must not exceed 2 years", nil)
		return
	}
	s.audit(r, info, "export.ical", "user", info.User.ID, "success", "", from+".."+to)
	exportHeaders(w, "text/calendar; charset=utf-8", "yice-"+from+"_"+to+".ics")
	if err := export.WriteICS(r.Context(), s.Store, info.User.ID, from, to, w); err != nil {
		s.Logger.Printf("export ical failed: %v", err)
	}
}

var _ = store.Now
