package api

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"time"

	"yice/internal/store"
)

func (s *Server) handleListAttachments(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	items, err := s.Store.ListAttachments(r.Context(), info.User.ID, r.URL.Query().Get("item_id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"attachments": items})
}

func (s *Server) handleUploadAttachment(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	r.Body = http.MaxBytesReader(w, r.Body, store.MaxAttachmentBytes+1<<20)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		validationFailed(w, r, "file", "multipart/form-data with item_id and file is required")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	itemID := r.FormValue("item_id")
	file, hdr, err := r.FormFile("file")
	if err != nil {
		validationFailed(w, r, "file", "file field is required")
		return
	}
	defer file.Close()
	buf, err := io.ReadAll(io.LimitReader(file, store.MaxAttachmentBytes+1))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "failed to read uploaded file", nil)
		return
	}
	if len(buf) > store.MaxAttachmentBytes {
		writeError(w, r, http.StatusRequestEntityTooLarge, "payload_too_large", "attachment exceeds 10 MiB", nil)
		return
	}
	out, err := s.Store.CreateAttachment(r.Context(), info.User.ID, itemID, hdr.Filename, buf)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "attachment.created", "attachment", out.ID, "success", "", out.FileName)
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleGetAttachment(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	out, err := s.Store.GetAttachment(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAttachmentFile(w http.ResponseWriter, r *http.Request) {
	info := authFrom(r)
	a, err := s.Store.GetAttachment(r.Context(), info.User.ID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	path := s.Store.AttachmentPath(a)
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, r, http.StatusNotFound, "not_found", "attachment file missing", nil)
			return
		}
		s.Logger.Printf("request_id=%s method=%s path=%s attachment_read_failed: %v", requestIDFrom(r), r.Method, r.URL.Path, err)
		writeError(w, r, http.StatusInternalServerError, "attachment_read_failed", "attachment file could not be read; check server storage and logs with request_id", map[string]any{"retryable": false})
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", a.Mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": a.FileName})
	if disposition == "" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Disposition", disposition)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, a.FileName, time.Now(), f)
}

func (s *Server) handleDeleteAttachment(w http.ResponseWriter, r *http.Request) {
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
	out, err := s.Store.DeleteAttachment(r.Context(), info.User.ID, id, rev)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	s.audit(r, info, "attachment.deleted", "attachment", id, "success", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "item": out})
}
