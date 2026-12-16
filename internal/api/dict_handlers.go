package api

import (
	"errors"
	"net/http"

	"yice/internal/store"
)

func (s *Server) registerDictRoutes(mux *http.ServeMux, a func(http.HandlerFunc) http.HandlerFunc, idem func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/v1/lists", a(s.handleListLists))
	mux.HandleFunc("POST /api/v1/lists", a(idem(s.handleCreateList)))
	mux.HandleFunc("GET /api/v1/lists/{id}", a(s.handleGetList))
	mux.HandleFunc("PUT /api/v1/lists/{id}", a(s.handlePutList))
	mux.HandleFunc("DELETE /api/v1/lists/{id}", a(s.handleDeleteList))

	mux.HandleFunc("GET /api/v1/accounts", a(s.handleListAccounts))
	mux.HandleFunc("POST /api/v1/accounts", a(idem(s.handleCreateAccount)))
	mux.HandleFunc("GET /api/v1/accounts/{id}", a(s.handleGetAccount))
	mux.HandleFunc("PUT /api/v1/accounts/{id}", a(s.handlePutAccount))
	mux.HandleFunc("DELETE /api/v1/accounts/{id}", a(s.handleDeleteAccount))

	mux.HandleFunc("GET /api/v1/categories", a(s.handleListCategories))
	mux.HandleFunc("POST /api/v1/categories", a(idem(s.handleCreateCategory)))
	mux.HandleFunc("GET /api/v1/categories/{id}", a(s.handleGetCategory))
	mux.HandleFunc("PUT /api/v1/categories/{id}", a(s.handlePutCategory))
	mux.HandleFunc("DELETE /api/v1/categories/{id}", a(s.handleDeleteCategory))

	mux.HandleFunc("GET /api/v1/tags", a(s.handleListTags))
	mux.HandleFunc("POST /api/v1/tags", a(idem(s.handleCreateTag)))
	mux.HandleFunc("GET /api/v1/tags/{id}", a(s.handleGetTag))
	mux.HandleFunc("PUT /api/v1/tags/{id}", a(s.handlePutTag))
	mux.HandleFunc("DELETE /api/v1/tags/{id}", a(s.handleDeleteTag))
}

func includeArchived(r *http.Request) bool {
	v := r.URL.Query().Get("include_archived")
	return v == "1" || v == "true"
}

// Lists
func (s *Server) handleListLists(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	items, err := s.Store.ListLists(r.Context(), info.User.ID, includeArchived(r))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lists": items})
}
func (s *Server) handleCreateList(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var in store.List
	if err := decodeJSONBody(w, r, &in, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.CreateList(r.Context(), info.User.ID, &in)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "list.created", "list", out.ID, "success", "", "")
	writeJSON(w, http.StatusCreated, out)
}
func (s *Server) handleGetList(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.Store.GetList(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
func (s *Server) handlePutList(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	rev, err := parseIfMatchRev(r)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	var in store.List
	if err := decodeJSONBody(w, r, &in, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.UpdateList(r.Context(), info.User.ID, id, rev, &in)
	if err != nil {
		if errors.Is(err, store.ErrVersionConflict) {
			cur, _ := s.Store.GetList(r.Context(), info.User.ID, id)
			if s.conflict(w, r, err, cur) {
				return
			}
		}
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "list.updated", "list", id, "success", "", "")
	writeJSON(w, http.StatusOK, out)
}
func (s *Server) handleDeleteList(w http.ResponseWriter, r *http.Request) {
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
	out, err := s.Store.ArchiveList(r.Context(), info.User.ID, id, rev)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "list.archived", "list", id, "success", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"archived": true, "item": out})
}

// Accounts
func (s *Server) handleListAccounts(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	items, err := s.Store.ListAccounts(r.Context(), info.User.ID, includeArchived(r))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": items})
}
func (s *Server) handleCreateAccount(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var in store.Account
	if err := decodeJSONBody(w, r, &in, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.CreateAccount(r.Context(), info.User.ID, &in)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "account.created", "account", out.ID, "success", "", "")
	writeJSON(w, http.StatusCreated, out)
}
func (s *Server) handleGetAccount(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.Store.GetAccount(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
func (s *Server) handlePutAccount(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	rev, err := parseIfMatchRev(r)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	var in store.Account
	if err := decodeJSONBody(w, r, &in, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.UpdateAccount(r.Context(), info.User.ID, id, rev, &in)
	if err != nil {
		if errors.Is(err, store.ErrVersionConflict) {
			cur, _ := s.Store.GetAccount(r.Context(), info.User.ID, id)
			if s.conflict(w, r, err, cur) {
				return
			}
		}
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "account.updated", "account", id, "success", "", "")
	writeJSON(w, http.StatusOK, out)
}
func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	s.archiveDictHandler(w, r, "account", func(id string, rev int64) (any, error) {
		return s.Store.ArchiveAccount(r.Context(), authFrom(r).User.ID, id, rev)
	})
}

// Categories
func (s *Server) handleListCategories(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	items, err := s.Store.ListCategories(r.Context(), info.User.ID, includeArchived(r))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"categories": items})
}
func (s *Server) handleCreateCategory(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var in store.Category
	if err := decodeJSONBody(w, r, &in, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.CreateCategory(r.Context(), info.User.ID, &in)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "category.created", "category", out.ID, "success", "", "")
	writeJSON(w, http.StatusCreated, out)
}
func (s *Server) handleGetCategory(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.Store.GetCategory(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
func (s *Server) handlePutCategory(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	rev, err := parseIfMatchRev(r)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	var in store.Category
	if err := decodeJSONBody(w, r, &in, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.UpdateCategory(r.Context(), info.User.ID, id, rev, &in)
	if err != nil {
		if errors.Is(err, store.ErrVersionConflict) {
			cur, _ := s.Store.GetCategory(r.Context(), info.User.ID, id)
			if s.conflict(w, r, err, cur) {
				return
			}
		}
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "category.updated", "category", id, "success", "", "")
	writeJSON(w, http.StatusOK, out)
}
func (s *Server) handleDeleteCategory(w http.ResponseWriter, r *http.Request) {
	s.archiveDictHandler(w, r, "category", func(id string, rev int64) (any, error) {
		return s.Store.ArchiveCategory(r.Context(), authFrom(r).User.ID, id, rev)
	})
}

// Tags
func (s *Server) handleListTags(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	items, err := s.Store.ListTags(r.Context(), info.User.ID, includeArchived(r))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tags": items})
}
func (s *Server) handleCreateTag(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	var in store.Tag
	if err := decodeJSONBody(w, r, &in, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.CreateTag(r.Context(), info.User.ID, &in)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "tag.created", "tag", out.ID, "success", "", "")
	writeJSON(w, http.StatusCreated, out)
}
func (s *Server) handleGetTag(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.Store.GetTag(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
func (s *Server) handlePutTag(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	id := r.PathValue("id")
	rev, err := parseIfMatchRev(r)
	if err != nil {
		handleDecodeError(w, r, err)
		return
	}
	var in store.Tag
	if err := decodeJSONBody(w, r, &in, 64<<10); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	out, err := s.Store.UpdateTag(r.Context(), info.User.ID, id, rev, &in)
	if err != nil {
		if errors.Is(err, store.ErrVersionConflict) {
			cur, _ := s.Store.GetTag(r.Context(), info.User.ID, id)
			if s.conflict(w, r, err, cur) {
				return
			}
		}
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "tag.updated", "tag", id, "success", "", "")
	writeJSON(w, http.StatusOK, out)
}
func (s *Server) handleDeleteTag(w http.ResponseWriter, r *http.Request) {
	s.archiveDictHandler(w, r, "tag", func(id string, rev int64) (any, error) {
		return s.Store.ArchiveTag(r.Context(), authFrom(r).User.ID, id, rev)
	})
}

func (s *Server) archiveDictHandler(w http.ResponseWriter, r *http.Request, kind string, fn func(id string, rev int64) (any, error)) {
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
	out, err := fn(id, rev)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, kind+".archived", kind, id, "success", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"archived": true, "item": out})
}
