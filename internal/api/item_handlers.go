package api

import (
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	"yice/internal/store"
)

func timeNowDate() string { return time.Now().UTC().Format("2006-01-02") }

func satAddInt64(a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	if b < 0 && a < math.MinInt64-b {
		return math.MinInt64
	}
	return a + b
}

func satMulInt64(a, b int64) int64 {
	if a == 0 || b == 0 {
		return 0
	}
	if a > 0 {
		if b > 0 {
			if a > math.MaxInt64/b {
				return math.MaxInt64
			}
		} else if b < math.MinInt64/a {
			return math.MinInt64
		}
	} else {
		if b > 0 {
			if a < math.MinInt64/b {
				return math.MinInt64
			}
		} else if a < math.MaxInt64/b {
			return math.MaxInt64
		}
	}
	return a * b
}

func addDays(date string, n int) string {
	t, _ := time.Parse("2006-01-02", date)
	return t.AddDate(0, 0, n).Format("2006-01-02")
}

func (s *Server) conflict(w http.ResponseWriter, r *http.Request, err error, current any) bool {
	if errors.Is(err, store.ErrVersionConflict) {
		writeError(w, r, http.StatusConflict, "version_conflict", "If-Match rev is outdated", map[string]any{"current": current})
		return true
	}
	return false
}

func (s *Server) handleListTodos(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	limit, err := queryInt(r, "limit", 100)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	offset, err := queryInt(r, "offset", 0)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	items, total, err := s.Store.ListTodos(r.Context(), info.User.ID, store.TodoFilter{
		Status: r.URL.Query().Get("status"), ListID: r.URL.Query().Get("list_id"), Limit: limit, Offset: offset,
	})
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"todos": items, "total": total, "limit": limit, "offset": offset})
}

func (s *Server) handleCreateTodo(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var in store.Todo
	if err := decodeJSONBody(w, r, &in, 2<<20); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.CreateTodo(r.Context(), info.User.ID, &in)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "todo.created", "item", out.ID, "success", "", "")
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleGetTodo(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.Store.GetTodo(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePutTodo(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	rev, err := parseIfMatchRev(r)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	var in store.Todo
	if err := decodeJSONBody(w, r, &in, 2<<20); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.UpdateTodo(r.Context(), info.User.ID, id, rev, &in)
	if err != nil {
		if errors.Is(err, store.ErrVersionConflict) {
			cur, _ := s.Store.GetTodo(r.Context(), info.User.ID, id)
			if s.conflict(w, r, err, cur) {
				return
			}
		}
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "todo.updated", "item", out.ID, "success", "", "")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDeleteTodo(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	rev := int64(0)
	if r.Header.Get("If-Match") != "" {
		var err error
		rev, err = parseIfMatchRev(r)
		if err != nil {
			handleDecodeError(w, r, err)
			return
		}
	}
	if rev == 0 {
		cur, err := s.Store.GetTodo(r.Context(), info.User.ID, id)
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		rev = cur.Rev
	}
	out, err := s.Store.DeleteItem(r.Context(), info.User.ID, id, store.TypeTodo, rev)
	if err != nil {
		if errors.Is(err, store.ErrVersionConflict) {
			cur, _ := s.Store.GetTodo(r.Context(), info.User.ID, id)
			s.conflict(w, r, err, cur)
			return
		}
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "todo.deleted", "item", id, "success", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "item": out})
}

func (s *Server) handleCompleteTodo(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		OccurrenceKey string `json:"occurrence_key"`
	}
	if err := decodeOptionalJSONBody(w, r, &req, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.CompleteTodo(r.Context(), info.User.ID, r.PathValue("id"), req.OccurrenceKey)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "todo.completed", "item", out.ID, "success", "", "")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleUncompleteTodo(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	key := r.URL.Query().Get("occurrence_key")
	out, err := s.Store.UncompleteTodo(r.Context(), info.User.ID, r.PathValue("id"), key)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "todo.uncompleted", "item", out.ID, "success", "", "")
	writeJSON(w, http.StatusOK, out)
}

// ---- Memo ----

func (s *Server) handleListMemos(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	limit, err := queryInt(r, "limit", 100)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	offset, err := queryInt(r, "offset", 0)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	items, total, err := s.Store.ListMemos(r.Context(), info.User.ID, limit, offset)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"memos": items, "total": total, "limit": limit, "offset": offset})
}

func (s *Server) handleCreateMemo(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var in store.Memo
	if err := decodeJSONBody(w, r, &in, 2<<20); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.CreateMemo(r.Context(), info.User.ID, &in)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "memo.created", "item", out.ID, "success", "", "")
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleGetMemo(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.Store.GetMemo(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePutMemo(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	rev, err := parseIfMatchRev(r)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	var in store.Memo
	if err := decodeJSONBody(w, r, &in, 2<<20); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.UpdateMemo(r.Context(), info.User.ID, id, rev, &in)
	if err != nil {
		if errors.Is(err, store.ErrVersionConflict) {
			cur, _ := s.Store.GetMemo(r.Context(), info.User.ID, id)
			if s.conflict(w, r, err, cur) {
				return
			}
		}
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "memo.updated", "item", out.ID, "success", "", "")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDeleteMemo(w http.ResponseWriter, r *http.Request) {
	s.deleteSimple(w, r, store.TypeMemo)
}

func (s *Server) deleteSimple(w http.ResponseWriter, r *http.Request, typ string) {
	info := authFrom(r)
	id := r.PathValue("id")
	var rev int64
	if r.Header.Get("If-Match") != "" {
		var err error
		rev, err = parseIfMatchRev(r)
		if err != nil {
			handleDecodeError(w, r, err)
			return
		}
	} else {
		cur, err := s.getCurrentForType(r, info.User.ID, typ, id)
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		rev = currentRev(cur)
	}
	out, err := s.Store.DeleteItem(r.Context(), info.User.ID, id, typ, rev)
	if err != nil {
		if errors.Is(err, store.ErrVersionConflict) {
			cur, _ := s.getCurrentForType(r, info.User.ID, typ, id)
			s.conflict(w, r, err, cur)
			return
		}
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, typ+".deleted", "item", id, "success", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "item": out})
}

func (s *Server) getCurrentForType(r *http.Request, ownerID, typ, id string) (any, error) {
	ctx := r.Context()
	switch typ {
	case store.TypeTodo:
		return s.Store.GetTodo(ctx, ownerID, id)
	case store.TypeMemo:
		return s.Store.GetMemo(ctx, ownerID, id)
	case store.TypeDiary:
		return s.Store.GetDiary(ctx, ownerID, id)
	case store.TypeEvent:
		return s.Store.GetEvent(ctx, ownerID, id)
	case store.TypeSubscription:
		return s.Store.GetSubscription(ctx, ownerID, id)
	case store.TypeLedgerEntry:
		return s.Store.GetLedgerEntry(ctx, ownerID, id)
	}
	return nil, store.ErrNotFound
}

func currentRev(v any) int64 {
	switch x := v.(type) {
	case *store.Todo:
		return x.Rev
	case *store.Memo:
		return x.Rev
	case *store.Diary:
		return x.Rev
	case *store.Event:
		return x.Rev
	case *store.Subscription:
		return x.Rev
	case *store.LedgerEntry:
		return x.Rev
	case *store.ItemCommon:
		return x.Rev
	}
	return 0
}

// ---- Diary ----

func (s *Server) handleListDiaries(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	limit, err := queryInt(r, "limit", 100)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	offset, err := queryInt(r, "offset", 0)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	items, total, err := s.Store.ListDiaries(r.Context(), info.User.ID, r.URL.Query().Get("from"), r.URL.Query().Get("to"), limit, offset)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"diaries": items, "total": total, "limit": limit, "offset": offset})
}

func (s *Server) handleCreateDiary(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var in store.Diary
	if err := decodeJSONBody(w, r, &in, 2<<20); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.CreateDiary(r.Context(), info.User.ID, &in)
	if err != nil {
		if errors.Is(err, store.ErrDiaryDateTaken) {
			writeError(w, r, http.StatusConflict, "diary_date_taken", "a live diary already exists for that date", nil)
			return
		}
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "diary.created", "item", out.ID, "success", "", "")
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleGetDiary(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.Store.GetDiary(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetDiaryByDate(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.Store.GetDiaryByDate(r.Context(), info.User.ID, r.PathValue("date"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePutDiary(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	rev, err := parseIfMatchRev(r)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	var in store.Diary
	if err := decodeJSONBody(w, r, &in, 2<<20); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.UpdateDiary(r.Context(), info.User.ID, id, rev, &in)
	if err != nil {
		if errors.Is(err, store.ErrVersionConflict) {
			cur, _ := s.Store.GetDiary(r.Context(), info.User.ID, id)
			if s.conflict(w, r, err, cur) {
				return
			}
		}
		if errors.Is(err, store.ErrDiaryDateTaken) {
			writeError(w, r, http.StatusConflict, "diary_date_taken", "a live diary already exists for that date", nil)
			return
		}
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "diary.updated", "item", out.ID, "success", "", "")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDeleteDiary(w http.ResponseWriter, r *http.Request) {
	s.deleteSimple(w, r, store.TypeDiary)
}

// ---- Event ----

func (s *Server) handleListEvents(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	limit, err := queryInt(r, "limit", 100)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	offset, err := queryInt(r, "offset", 0)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	items, total, err := s.Store.ListEvents(r.Context(), info.User.ID, limit, offset)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": items, "total": total, "limit": limit, "offset": offset})
}

func (s *Server) handleCreateEvent(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var in store.Event
	if err := decodeJSONBody(w, r, &in, 2<<20); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.CreateEvent(r.Context(), info.User.ID, &in)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "event.created", "item", out.ID, "success", "", "")
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleGetEvent(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.Store.GetEvent(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePutEvent(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	rev, err := parseIfMatchRev(r)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	var in store.Event
	if err := decodeJSONBody(w, r, &in, 2<<20); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.UpdateEvent(r.Context(), info.User.ID, id, rev, &in)
	if err != nil {
		if errors.Is(err, store.ErrVersionConflict) {
			cur, _ := s.Store.GetEvent(r.Context(), info.User.ID, id)
			if s.conflict(w, r, err, cur) {
				return
			}
		}
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "event.updated", "item", out.ID, "success", "", "")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDeleteEvent(w http.ResponseWriter, r *http.Request) {
	s.deleteSimple(w, r, store.TypeEvent)
}

func (s *Server) handleOverrideEventOccurrence(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		StartsAt  *string `json:"starts_at"`
		EndsAt    *string `json:"ends_at"`
		StartDate *string `json:"start_date"`
		EndDate   *string `json:"end_date"`
	}
	if err := decodeJSONBody(w, r, &req, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	// Path key is occurrence_key (opaque; may include ':' — use wildcard? Go path values don't include slashes).
	key := r.PathValue("key")
	out, err := s.Store.OverrideEventOccurrence(r.Context(), info.User.ID, r.PathValue("id"), key, req.StartsAt, req.EndsAt, req.StartDate, req.EndDate)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "event.occurrence_overridden", "item", out.ID, "success", "", key)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSkipOccurrence(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	typ := store.TypeEvent
	if strings.HasPrefix(r.URL.Path, "/api/v1/subscriptions/") {
		typ = store.TypeSubscription
	} else if strings.HasPrefix(r.URL.Path, "/api/v1/todos/") {
		typ = store.TypeTodo
	}
	key := r.PathValue("key")
	out, err := s.Store.SkipOccurrence(r.Context(), info.User.ID, id, typ, key)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, typ+".occurrence_skipped", "item", id, "success", "", key)
	writeJSON(w, http.StatusOK, map[string]any{"skipped": true, "occurrence_key": key, "item": out})
}

func (s *Server) handleDeleteException(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	typ := store.TypeEvent
	if strings.HasPrefix(r.URL.Path, "/api/v1/subscriptions/") {
		typ = store.TypeSubscription
	}
	key := r.PathValue("key")
	if key == "" {
		key = r.URL.Query().Get("occurrence_key")
	}
	out, err := s.Store.DeleteOccurrenceException(r.Context(), info.User.ID, id, typ, key)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, typ+".exception_deleted", "item", id, "success", "", key)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "item": out})
}

func (s *Server) handleRestoreItem(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	cur, err := s.Store.GetItemCommon(r.Context(), info.User.ID, id)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	out, err := s.Store.RestoreItem(r.Context(), info.User.ID, id)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "item.restored", "item", id, "success", "", cur.Type)
	writeJSON(w, http.StatusOK, map[string]any{"restored": true, "item": out})
}

// ---- Ledger ----

func (s *Server) handleListLedger(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	limit, err := queryInt(r, "limit", 100)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	offset, err := queryInt(r, "offset", 0)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	items, total, err := s.Store.ListLedgerEntries(r.Context(), info.User.ID, store.LedgerFilter{
		From: r.URL.Query().Get("from"), To: r.URL.Query().Get("to"),
		Direction: r.URL.Query().Get("direction"), AccountID: r.URL.Query().Get("account_id"),
		CategoryID: r.URL.Query().Get("category_id"), IncludeVoid: r.URL.Query().Get("include_void") == "1" || r.URL.Query().Get("include_void") == "true",
		Limit: limit, Offset: offset,
	})
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": items, "total": total, "limit": limit, "offset": offset})
}

func (s *Server) handleCreateLedger(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var in store.LedgerEntry
	if err := decodeJSONBody(w, r, &in, 2<<20); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.CreateLedgerEntry(r.Context(), info.User.ID, &in)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "ledger.created", "item", out.ID, "success", "", "")
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleGetLedger(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.Store.GetLedgerEntry(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePutLedger(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	rev, err := parseIfMatchRev(r)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	var in store.LedgerEntry
	if err := decodeJSONBody(w, r, &in, 2<<20); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.UpdateLedgerEntry(r.Context(), info.User.ID, id, rev, &in)
	if err != nil {
		if errors.Is(err, store.ErrVersionConflict) {
			cur, _ := s.Store.GetLedgerEntry(r.Context(), info.User.ID, id)
			if s.conflict(w, r, err, cur) {
				return
			}
		}
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "ledger.updated", "item", out.ID, "success", "", "")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleVoidLedger(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	var rev int64
	if r.Header.Get("If-Match") != "" {
		var err error
		rev, err = parseIfMatchRev(r)
		if err != nil {
			handleDecodeError(w, r, err)
			return
		}
	}
	out, err := s.Store.VoidLedgerEntry(r.Context(), info.User.ID, id, rev)
	if err != nil {
		if errors.Is(err, store.ErrVersionConflict) {
			cur, _ := s.Store.GetLedgerEntry(r.Context(), info.User.ID, id)
			s.conflict(w, r, err, cur)
			return
		}
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "ledger.voided", "item", id, "success", "", "")
	writeJSON(w, http.StatusOK, out)
}

// ---- Subscription ----

func (s *Server) handleListSubscriptions(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	limit, err := queryInt(r, "limit", 100)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	offset, err := queryInt(r, "offset", 0)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	items, total, err := s.Store.ListSubscriptions(r.Context(), info.User.ID, r.URL.Query().Get("status"), limit, offset)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"subscriptions": items, "total": total, "limit": limit, "offset": offset})
}

func (s *Server) handleCreateSubscription(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var in store.Subscription
	if err := decodeJSONBody(w, r, &in, 2<<20); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.CreateSubscription(r.Context(), info.User.ID, &in)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "subscription.created", "item", out.ID, "success", "", "")
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleGetSubscription(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.Store.GetSubscription(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePutSubscription(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	rev, err := parseIfMatchRev(r)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	var in store.Subscription
	if err := decodeJSONBody(w, r, &in, 2<<20); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.UpdateSubscription(r.Context(), info.User.ID, id, rev, &in)
	if err != nil {
		if errors.Is(err, store.ErrVersionConflict) {
			cur, _ := s.Store.GetSubscription(r.Context(), info.User.ID, id)
			if s.conflict(w, r, err, cur) {
				return
			}
		}
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "subscription.updated", "item", out.ID, "success", "", "")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDeleteSubscription(w http.ResponseWriter, r *http.Request) {
	s.deleteSimple(w, r, store.TypeSubscription)
}

func (s *Server) handleListTerms(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	sub, err := s.Store.GetSubscription(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"terms": sub.Terms})
}

func (s *Server) handleAddTerm(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var in store.SubscriptionTerm
	if err := decodeJSONBody(w, r, &in, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.AddSubscriptionTerm(r.Context(), info.User.ID, r.PathValue("id"), &in)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "subscription.term_added", "item", out.ID, "success", "", in.EffectiveFrom)
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleSettleSubscription(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var req struct {
		PeriodKey    string  `json:"period_key"`
		OccurredDate string  `json:"occurred_date"`
		Note         string  `json:"note"`
		AccountID    *string `json:"account_id"`
		CategoryID   *string `json:"category_id"`
	}
	if err := decodeJSONBody(w, r, &req, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.SettleSubscription(r.Context(), info.User.ID, r.PathValue("id"), req.PeriodKey, req.OccurredDate, req.Note, req.AccountID, req.CategoryID)
	if err != nil {
		if errors.Is(err, store.ErrOccurrenceSettled) {
			writeError(w, r, http.StatusConflict, "occurrence_already_settled", "period is already settled", nil)
			return
		}
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "subscription.settled", "item", out.ID, "success", "", req.PeriodKey)
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleSubscriptionSummary(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	subs, _, err := s.Store.ListSubscriptions(r.Context(), info.User.ID, "active", 500, 0)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	type summary struct {
		Currency         string `json:"currency"`
		MonthlyMinor     int64  `json:"monthly_minor"`
		YearlyMinor      int64  `json:"yearly_minor"`
		Upcoming30dMinor int64  `json:"upcoming_30d_minor"`
	}
	byCur := map[string]*summary{}
	loc := time.UTC
	if tz := r.URL.Query().Get("tz"); tz != "" {
		l, err := time.LoadLocation(tz)
		if err != nil {
			validationFailed(w, r, "tz", "invalid tz")
			return
		}
		loc = l
	}
	today := r.URL.Query().Get("date")
	if today == "" {
		today = time.Now().In(loc).Format("2006-01-02")
	} else if _, err := time.Parse("2006-01-02", today); err != nil {
		validationFailed(w, r, "date", "date must be YYYY-MM-DD")
		return
	}
	to30 := addDays(today, 30)
	for _, sub := range subs {
		var term *store.SubscriptionTerm
		for i := range sub.Terms {
			if sub.Terms[i].EffectiveFrom <= today {
				term = &sub.Terms[i]
			}
		}
		if term == nil && len(sub.Terms) > 0 {
			term = &sub.Terms[0]
		}
		if term == nil {
			continue
		}
		sum := byCur[term.Currency]
		if sum == nil {
			sum = &summary{Currency: term.Currency}
			byCur[term.Currency] = sum
		}
		interval := int64(term.Interval)
		if interval < 1 {
			interval = 1
		}
		var monthly int64
		switch term.Freq {
		case "DAILY":
			monthly = satMulInt64(term.AmountMinor, 365) / 12 / interval
		case "WEEKLY":
			monthly = satMulInt64(term.AmountMinor, 52) / 12 / interval
		case "MONTHLY":
			monthly = term.AmountMinor / interval
		case "YEARLY":
			monthly = term.AmountMinor / 12 / interval
		}
		sum.MonthlyMinor = satAddInt64(sum.MonthlyMinor, monthly)
		sum.YearlyMinor = satAddInt64(sum.YearlyMinor, satMulInt64(monthly, 12))
		dates, err := s.Store.SubscriptionOccurrencesForExport(r.Context(), info.User.ID, sub.ID, today, to30)
		if err == nil {
			sum.Upcoming30dMinor = satAddInt64(sum.Upcoming30dMinor, satMulInt64(int64(len(dates)), term.AmountMinor))
		}
	}
	out := []*summary{}
	for _, v := range byCur {
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"date": today, "summary": out})
}
