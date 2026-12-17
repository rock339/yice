package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"

	_ "golang.org/x/image/webp"

	"yice/internal/auth"
)

const MaxAttachmentBytes = 10 << 20

// MaxAttachmentPixels bounds decoded image dimensions to avoid decompression
// bombs; decoded RGBA memory is roughly 4 bytes per pixel.
const MaxAttachmentPixels = 25_000_000

func (s *Store) AttachmentsDir() string {
	return filepath.Join(s.Dir, "attachments")
}

// maxConcurrentImageDecodes bounds peak memory used by full image decodes
// (each accepted image is capped at MaxAttachmentPixels ≈ 100 MiB RGBA).
const maxConcurrentImageDecodes = 2

var attachmentDecodeSem = make(chan struct{}, maxConcurrentImageDecodes)

func detectImageMimeBounded(ctx context.Context, data []byte) (string, int, int, error) {
	select {
	case attachmentDecodeSem <- struct{}{}:
		defer func() { <-attachmentDecodeSem }()
	case <-ctx.Done():
		return "", 0, 0, ctx.Err()
	}
	return DetectImageMime(data)
}

// DetectImageMime fully decodes the image and returns the detected MIME type and
// dimensions. Only PNG, JPEG and WebP are accepted; SVG, HTML and malformed
// content are rejected regardless of the client-declared Content-Type.
func DetectImageMime(data []byte) (string, int, int, error) {
	if len(data) == 0 {
		return "", 0, 0, invalidField("file", "attachment must not be empty")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", 0, 0, invalidField("file", "unsupported or corrupt image")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return "", 0, 0, invalidField("file", "invalid image dimensions")
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxAttachmentPixels {
		return "", 0, 0, invalidField("file", "image %dx%d exceeds the %d pixel limit", cfg.Width, cfg.Height, MaxAttachmentPixels)
	}
	img, decodedFormat, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", 0, 0, invalidField("file", "image could not be fully decoded")
	}
	if decodedFormat != format {
		return "", 0, 0, invalidField("file", "image format changed during decode")
	}
	var mime string
	switch format {
	case "png":
		mime = "image/png"
	case "jpeg":
		mime = "image/jpeg"
	case "webp":
		mime = "image/webp"
	default:
		return "", 0, 0, invalidField("file", "only PNG, JPEG and WebP images are supported")
	}
	bounds := img.Bounds()
	if bounds.Dx() <= 0 || bounds.Dy() <= 0 {
		return "", 0, 0, invalidField("file", "invalid image bounds")
	}
	return mime, cfg.Width, cfg.Height, nil
}

func (s *Store) CreateAttachment(ctx context.Context, ownerID, itemID, fileName string, data []byte) (*Attachment, error) {
	if len(data) == 0 || len(data) > MaxAttachmentBytes {
		return nil, invalidField("file", "attachment must be 1 byte..10 MiB")
	}
	mimeType, width, height, err := detectImageMimeBounded(ctx, data)
	if err != nil {
		return nil, err
	}
	fileName = strings.TrimSpace(filepath.Base(fileName))
	if fileName == "" || fileName == "." || fileName == "/" {
		fileName = "image"
	}
	row, err := loadItemRow(ctx, s.DB, ownerID, itemID, false)
	if err != nil {
		return nil, err
	}
	_ = row
	sum := sha256Hex(data)
	storageKey := sum[:2] + "/" + sum
	path := filepath.Join(s.AttachmentsDir(), filepath.FromSlash(storageKey))
	if _, statErr := os.Stat(path); errors.Is(statErr, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			return nil, err
		}
		if err := os.Rename(tmp, path); err != nil {
			os.Remove(tmp)
			return nil, err
		}
	}
	now := Now()
	w, h := width, height
	a := &Attachment{
		ID: auth.NewUUIDv7(), OwnerID: ownerID, ItemID: itemID, Kind: "image",
		FileName: truncTo(fileName, 200), Mime: mimeType, SizeBytes: int64(len(data)),
		SHA256: sum, StorageKey: storageKey, Width: &w, Height: &h, CreatedAt: now, Rev: 1,
	}
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO yice_attachments(id,owner_id,item_id,kind,file_name,mime,size_bytes,sha256,storage_key,width,height,created_at,rev)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,1)`,
			a.ID, a.OwnerID, a.ItemID, a.Kind, a.FileName, a.Mime, a.SizeBytes, a.SHA256, a.StorageKey, a.Width, a.Height, a.CreatedAt); err != nil {
			return err
		}
		return logChangeTx(ctx, tx, ownerID, "attachment", a.ID, 1, "upsert")
	})
	if err != nil {
		return nil, err
	}
	return a, nil
}

func scanAttachment(sc interface{ Scan(dest ...any) error }) (*Attachment, error) {
	var a Attachment
	var w, h sql.NullInt64
	var deleted sql.NullString
	err := sc.Scan(&a.ID, &a.OwnerID, &a.ItemID, &a.Kind, &a.FileName, &a.Mime, &a.SizeBytes, &a.SHA256, &a.StorageKey, &w, &h, &a.CreatedAt, &deleted, &a.Rev)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if w.Valid {
		v := int(w.Int64)
		a.Width = &v
	}
	if h.Valid {
		v := int(h.Int64)
		a.Height = &v
	}
	a.DeletedAt = scanNull(deleted)
	return &a, nil
}

const attachmentCols = `id,owner_id,item_id,kind,file_name,mime,size_bytes,sha256,storage_key,width,height,created_at,deleted_at,rev`

func (s *Store) GetAttachment(ctx context.Context, ownerID, id string) (*Attachment, error) {
	return scanAttachment(s.DB.QueryRowContext(ctx, `SELECT `+attachmentCols+` FROM yice_attachments WHERE owner_id=? AND id=? AND deleted_at IS NULL`, ownerID, id))
}

func (s *Store) ListAttachments(ctx context.Context, ownerID, itemID string) ([]*Attachment, error) {
	q := `SELECT ` + attachmentCols + ` FROM yice_attachments WHERE owner_id=? AND deleted_at IS NULL`
	args := []any{ownerID}
	if itemID != "" {
		q += ` AND item_id=?`
		args = append(args, itemID)
	}
	q += ` ORDER BY created_at ASC, id ASC`
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Attachment{}
	for rows.Next() {
		a, err := scanAttachment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListAllAttachments returns attachment metadata for export/backup.
func (s *Store) ListAllAttachments(ctx context.Context, ownerID string, includeDeleted bool) ([]*Attachment, error) {
	q := `SELECT ` + attachmentCols + ` FROM yice_attachments WHERE owner_id=?`
	if !includeDeleted {
		q += ` AND deleted_at IS NULL`
	}
	q += ` ORDER BY created_at ASC, id ASC`
	rows, err := s.DB.QueryContext(ctx, q, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Attachment{}
	for rows.Next() {
		a, err := scanAttachment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) AttachmentPath(a *Attachment) string {
	return filepath.Join(s.AttachmentsDir(), filepath.FromSlash(a.StorageKey))
}

func (s *Store) DeleteAttachment(ctx context.Context, ownerID, id string, baseRev int64) (*Attachment, error) {
	var out *Attachment
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		a, err := scanAttachment(tx.QueryRowContext(ctx, `SELECT `+attachmentCols+` FROM yice_attachments WHERE owner_id=? AND id=?`, ownerID, id))
		if err != nil {
			return err
		}
		if a.DeletedAt != nil {
			out = a
			return nil
		}
		if baseRev > 0 && a.Rev != baseRev {
			return ErrVersionConflict
		}
		now := Now()
		newRev := a.Rev + 1
		if _, err := tx.ExecContext(ctx, `UPDATE yice_attachments SET deleted_at=?, rev=? WHERE owner_id=? AND id=?`, now, newRev, ownerID, id); err != nil {
			return err
		}
		if err := logChangeTx(ctx, tx, ownerID, "attachment", id, newRev, "delete"); err != nil {
			return err
		}
		a.DeletedAt = &now
		a.Rev = newRev
		out = a
		return nil
	})
	return out, err
}
