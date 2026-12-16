package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"yice/internal/auth"
)

func validateName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 100 {
		return "", fmt.Errorf("%w: name must be 1..100 characters", ErrInvalid)
	}
	return name, nil
}

// ---- Lists ----

func (s *Store) CreateList(ctx context.Context, ownerID string, in *List) (*List, error) {
	name, err := validateName(in.Name)
	if err != nil {
		return nil, err
	}
	id, err := validateItemID(in.ID)
	if err != nil {
		return nil, err
	}
	in.ID = id
	in.Name = name
	in.ArchivedAt = nil
	in.Rev = 1
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO yice_lists(id,owner_id,name,position,rev) VALUES(?,?,?,?,1)`, id, ownerID, name, in.Position); err != nil {
			return err
		}
		return logChangeTx(ctx, tx, ownerID, "list", id, 1, "upsert")
	})
	if err != nil {
		return nil, err
	}
	return s.GetList(ctx, ownerID, id)
}

func (s *Store) GetList(ctx context.Context, ownerID, id string) (*List, error) {
	var l List
	var archived sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT id,owner_id,name,position,archived_at,rev FROM yice_lists WHERE owner_id=? AND id=?`, ownerID, id).
		Scan(&l.ID, &l.OwnerID, &l.Name, &l.Position, &archived, &l.Rev)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	l.ArchivedAt = scanNull(archived)
	return &l, nil
}

func (s *Store) ListLists(ctx context.Context, ownerID string, includeArchived bool) ([]*List, error) {
	q := `SELECT id,owner_id,name,position,archived_at,rev FROM yice_lists WHERE owner_id=?`
	if !includeArchived {
		q += ` AND archived_at IS NULL`
	}
	q += ` ORDER BY position ASC, name ASC, id ASC`
	rows, err := s.DB.QueryContext(ctx, q, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*List{}
	for rows.Next() {
		var l List
		var archived sql.NullString
		if err := rows.Scan(&l.ID, &l.OwnerID, &l.Name, &l.Position, &archived, &l.Rev); err != nil {
			return nil, err
		}
		l.ArchivedAt = scanNull(archived)
		out = append(out, &l)
	}
	return out, rows.Err()
}

func (s *Store) UpdateList(ctx context.Context, ownerID, id string, baseRev int64, in *List) (*List, error) {
	name, err := validateName(in.Name)
	if err != nil {
		return nil, err
	}
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		var rev int64
		err := tx.QueryRowContext(ctx, `SELECT rev FROM yice_lists WHERE owner_id=? AND id=? AND archived_at IS NULL`, ownerID, id).Scan(&rev)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if baseRev <= 0 || rev != baseRev {
			return ErrVersionConflict
		}
		newRev := rev + 1
		if _, err := tx.ExecContext(ctx, `UPDATE yice_lists SET name=?, position=?, rev=? WHERE owner_id=? AND id=?`, name, in.Position, newRev, ownerID, id); err != nil {
			return err
		}
		return logChangeTx(ctx, tx, ownerID, "list", id, newRev, "upsert")
	})
	if err != nil {
		return nil, err
	}
	return s.GetList(ctx, ownerID, id)
}

func (s *Store) ArchiveList(ctx context.Context, ownerID, id string, baseRev int64) (*List, error) {
	if _, err := s.archiveDict(ctx, ownerID, id, baseRev, "list", "yice_lists"); err != nil {
		return nil, err
	}
	return s.GetList(ctx, ownerID, id)
}

// ---- Accounts ----

func validateAccount(in *Account) error {
	name, err := validateName(in.Name)
	if err != nil {
		return err
	}
	in.Name = name
	in.Currency = strings.ToUpper(strings.TrimSpace(in.Currency))
	if in.Currency == "" {
		in.Currency = "CNY"
	}
	if len(in.Currency) != 3 {
		return fmt.Errorf("%w: currency must be 3-letter ISO 4217", ErrInvalid)
	}
	if len(in.Kind) > 50 {
		return fmt.Errorf("%w: kind too long", ErrInvalid)
	}
	return nil
}

func scanAccount(sc interface{ Scan(dest ...any) error }) (*Account, error) {
	var a Account
	var archived sql.NullString
	err := sc.Scan(&a.ID, &a.OwnerID, &a.Name, &a.Kind, &a.Currency, &a.OpeningBalanceMinor, &archived, &a.Rev)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	a.ArchivedAt = scanNull(archived)
	return &a, nil
}

func (s *Store) CreateAccount(ctx context.Context, ownerID string, in *Account) (*Account, error) {
	if err := validateAccount(in); err != nil {
		return nil, err
	}
	id, err := validateItemID(in.ID)
	if err != nil {
		return nil, err
	}
	in.ID = id
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO yice_accounts(id,owner_id,name,kind,currency,opening_balance_minor,rev) VALUES(?,?,?,?,?,?,1)`,
			id, ownerID, in.Name, in.Kind, in.Currency, in.OpeningBalanceMinor); err != nil {
			return err
		}
		return logChangeTx(ctx, tx, ownerID, "account", id, 1, "upsert")
	})
	if err != nil {
		return nil, err
	}
	return s.GetAccount(ctx, ownerID, id)
}

func (s *Store) GetAccount(ctx context.Context, ownerID, id string) (*Account, error) {
	return scanAccount(s.DB.QueryRowContext(ctx, `SELECT id,owner_id,name,kind,currency,opening_balance_minor,archived_at,rev FROM yice_accounts WHERE owner_id=? AND id=?`, ownerID, id))
}

func (s *Store) ListAccounts(ctx context.Context, ownerID string, includeArchived bool) ([]*Account, error) {
	q := `SELECT id,owner_id,name,kind,currency,opening_balance_minor,archived_at,rev FROM yice_accounts WHERE owner_id=?`
	if !includeArchived {
		q += ` AND archived_at IS NULL`
	}
	q += ` ORDER BY name ASC, id ASC`
	rows, err := s.DB.QueryContext(ctx, q, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Account{}
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) UpdateAccount(ctx context.Context, ownerID, id string, baseRev int64, in *Account) (*Account, error) {
	if err := validateAccount(in); err != nil {
		return nil, err
	}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var rev int64
		err := tx.QueryRowContext(ctx, `SELECT rev FROM yice_accounts WHERE owner_id=? AND id=? AND archived_at IS NULL`, ownerID, id).Scan(&rev)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if baseRev <= 0 || rev != baseRev {
			return ErrVersionConflict
		}
		newRev := rev + 1
		if _, err := tx.ExecContext(ctx, `UPDATE yice_accounts SET name=?, kind=?, currency=?, opening_balance_minor=?, rev=? WHERE owner_id=? AND id=?`,
			in.Name, in.Kind, in.Currency, in.OpeningBalanceMinor, newRev, ownerID, id); err != nil {
			return err
		}
		return logChangeTx(ctx, tx, ownerID, "account", id, newRev, "upsert")
	})
	if err != nil {
		return nil, err
	}
	return s.GetAccount(ctx, ownerID, id)
}

func (s *Store) ArchiveAccount(ctx context.Context, ownerID, id string, baseRev int64) (*Account, error) {
	if _, err := s.archiveDict(ctx, ownerID, id, baseRev, "account", "yice_accounts"); err != nil {
		return nil, err
	}
	return s.GetAccount(ctx, ownerID, id)
}

// ---- Categories ----

func validateCategory(in *Category) error {
	name, err := validateName(in.Name)
	if err != nil {
		return err
	}
	in.Name = name
	if in.Direction != "expense" && in.Direction != "income" {
		return fmt.Errorf("%w: direction must be expense or income", ErrInvalid)
	}
	if in.ParentID != nil && *in.ParentID != "" && !auth.IsUUIDv7(*in.ParentID) {
		return fmt.Errorf("%w: invalid parent_id", ErrInvalid)
	}
	if in.ParentID != nil && *in.ParentID == "" {
		in.ParentID = nil
	}
	return nil
}

func scanCategory(sc interface{ Scan(dest ...any) error }) (*Category, error) {
	var c Category
	var parent, archived sql.NullString
	err := sc.Scan(&c.ID, &c.OwnerID, &c.Name, &c.Direction, &parent, &archived, &c.Rev)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	c.ParentID = scanNull(parent)
	c.ArchivedAt = scanNull(archived)
	return &c, nil
}

func (s *Store) CreateCategory(ctx context.Context, ownerID string, in *Category) (*Category, error) {
	if err := validateCategory(in); err != nil {
		return nil, err
	}
	id, err := validateItemID(in.ID)
	if err != nil {
		return nil, err
	}
	in.ID = id
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO yice_categories(id,owner_id,name,direction,parent_id,rev) VALUES(?,?,?,?,?,1)`,
			id, ownerID, in.Name, in.Direction, in.ParentID); err != nil {
			return err
		}
		return logChangeTx(ctx, tx, ownerID, "category", id, 1, "upsert")
	})
	if err != nil {
		return nil, err
	}
	return s.GetCategory(ctx, ownerID, id)
}

func (s *Store) GetCategory(ctx context.Context, ownerID, id string) (*Category, error) {
	return scanCategory(s.DB.QueryRowContext(ctx, `SELECT id,owner_id,name,direction,parent_id,archived_at,rev FROM yice_categories WHERE owner_id=? AND id=?`, ownerID, id))
}

func (s *Store) ListCategories(ctx context.Context, ownerID string, includeArchived bool) ([]*Category, error) {
	q := `SELECT id,owner_id,name,direction,parent_id,archived_at,rev FROM yice_categories WHERE owner_id=?`
	if !includeArchived {
		q += ` AND archived_at IS NULL`
	}
	q += ` ORDER BY direction ASC, name ASC, id ASC`
	rows, err := s.DB.QueryContext(ctx, q, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Category{}
	for rows.Next() {
		c, err := scanCategory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) UpdateCategory(ctx context.Context, ownerID, id string, baseRev int64, in *Category) (*Category, error) {
	if err := validateCategory(in); err != nil {
		return nil, err
	}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var rev int64
		err := tx.QueryRowContext(ctx, `SELECT rev FROM yice_categories WHERE owner_id=? AND id=? AND archived_at IS NULL`, ownerID, id).Scan(&rev)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if baseRev <= 0 || rev != baseRev {
			return ErrVersionConflict
		}
		newRev := rev + 1
		if _, err := tx.ExecContext(ctx, `UPDATE yice_categories SET name=?, direction=?, parent_id=?, rev=? WHERE owner_id=? AND id=?`,
			in.Name, in.Direction, in.ParentID, newRev, ownerID, id); err != nil {
			return err
		}
		return logChangeTx(ctx, tx, ownerID, "category", id, newRev, "upsert")
	})
	if err != nil {
		return nil, err
	}
	return s.GetCategory(ctx, ownerID, id)
}

func (s *Store) ArchiveCategory(ctx context.Context, ownerID, id string, baseRev int64) (*Category, error) {
	if _, err := s.archiveDict(ctx, ownerID, id, baseRev, "category", "yice_categories"); err != nil {
		return nil, err
	}
	return s.GetCategory(ctx, ownerID, id)
}

// ---- Tags ----

func validateTag(in *Tag) error {
	name, err := validateName(in.Name)
	if err != nil {
		return err
	}
	in.Name = name
	return nil
}

func scanTag(sc interface{ Scan(dest ...any) error }) (*Tag, error) {
	var t Tag
	var archived sql.NullString
	err := sc.Scan(&t.ID, &t.OwnerID, &t.Name, &archived, &t.Rev)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.ArchivedAt = scanNull(archived)
	return &t, nil
}

func (s *Store) CreateTag(ctx context.Context, ownerID string, in *Tag) (*Tag, error) {
	if err := validateTag(in); err != nil {
		return nil, err
	}
	id, err := validateItemID(in.ID)
	if err != nil {
		return nil, err
	}
	in.ID = id
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO yice_tags(id,owner_id,name,rev) VALUES(?,?,?,1)`, id, ownerID, in.Name); err != nil {
			return err
		}
		return logChangeTx(ctx, tx, ownerID, "tag", id, 1, "upsert")
	})
	if err != nil {
		return nil, err
	}
	return s.GetTag(ctx, ownerID, id)
}

func (s *Store) GetTag(ctx context.Context, ownerID, id string) (*Tag, error) {
	return scanTag(s.DB.QueryRowContext(ctx, `SELECT id,owner_id,name,archived_at,rev FROM yice_tags WHERE owner_id=? AND id=?`, ownerID, id))
}

func (s *Store) ListTags(ctx context.Context, ownerID string, includeArchived bool) ([]*Tag, error) {
	q := `SELECT id,owner_id,name,archived_at,rev FROM yice_tags WHERE owner_id=?`
	if !includeArchived {
		q += ` AND archived_at IS NULL`
	}
	q += ` ORDER BY name ASC, id ASC`
	rows, err := s.DB.QueryContext(ctx, q, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Tag{}
	for rows.Next() {
		t, err := scanTag(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) UpdateTag(ctx context.Context, ownerID, id string, baseRev int64, in *Tag) (*Tag, error) {
	if err := validateTag(in); err != nil {
		return nil, err
	}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var rev int64
		err := tx.QueryRowContext(ctx, `SELECT rev FROM yice_tags WHERE owner_id=? AND id=? AND archived_at IS NULL`, ownerID, id).Scan(&rev)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if baseRev <= 0 || rev != baseRev {
			return ErrVersionConflict
		}
		newRev := rev + 1
		if _, err := tx.ExecContext(ctx, `UPDATE yice_tags SET name=?, rev=? WHERE owner_id=? AND id=?`, in.Name, newRev, ownerID, id); err != nil {
			return err
		}
		return logChangeTx(ctx, tx, ownerID, "tag", id, newRev, "upsert")
	})
	if err != nil {
		return nil, err
	}
	return s.GetTag(ctx, ownerID, id)
}

func (s *Store) ArchiveTag(ctx context.Context, ownerID, id string, baseRev int64) (*Tag, error) {
	if _, err := s.archiveDict(ctx, ownerID, id, baseRev, "tag", "yice_tags"); err != nil {
		return nil, err
	}
	return s.GetTag(ctx, ownerID, id)
}

// archiveDict marks a dictionary row archived and logs an upsert change.
func (s *Store) archiveDict(ctx context.Context, ownerID, id string, baseRev int64, kind, table string) (int64, error) {
	var newRev int64
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var rev int64
		var archived sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT rev,archived_at FROM `+table+` WHERE owner_id=? AND id=?`, ownerID, id).Scan(&rev, &archived)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if archived.Valid {
			newRev = rev
			return nil
		}
		if baseRev > 0 && rev != baseRev {
			return ErrVersionConflict
		}
		newRev = rev + 1
		if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET archived_at=?, rev=? WHERE owner_id=? AND id=?`, Now(), newRev, ownerID, id); err != nil {
			return err
		}
		return logChangeTx(ctx, tx, ownerID, kind, id, newRev, "upsert")
	})
	return newRev, err
}

func (s *Store) DeleteList(ctx context.Context, ownerID, id string, baseRev int64) (*List, error) {
	return s.ArchiveList(ctx, ownerID, id, baseRev)
}
func (s *Store) DeleteAccount(ctx context.Context, ownerID, id string, baseRev int64) (*Account, error) {
	return s.ArchiveAccount(ctx, ownerID, id, baseRev)
}
func (s *Store) DeleteCategory(ctx context.Context, ownerID, id string, baseRev int64) (*Category, error) {
	return s.ArchiveCategory(ctx, ownerID, id, baseRev)
}
func (s *Store) DeleteTag(ctx context.Context, ownerID, id string, baseRev int64) (*Tag, error) {
	return s.ArchiveTag(ctx, ownerID, id, baseRev)
}
