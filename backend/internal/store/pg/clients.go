package pg

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/store"
)

type rowScanner interface {
	Scan(dest ...any) error
}

func scanClient(row rowScanner) (store.Client, error) {
	var c store.Client
	err := row.Scan(&c.ID, &c.UserID, &c.Name, &c.Phone, &c.Email, &c.Note, &c.CreatedAt, &c.UpdatedAt)
	return c, err
}

func (s *Store) CreateClient(ctx context.Context, userID, name, phone, email, note string) (store.Client, error) {
	now := s.now()
	c := store.Client{
		ID: ids.New(), UserID: userID, Name: name, Phone: phone, Email: email, Note: note,
		CreatedAt: now, UpdatedAt: now,
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO clients (id, user_id, name, phone, email, note, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		c.ID, userID, name, phone, email, note, now, now)
	if err != nil {
		return store.Client{}, fmt.Errorf("tạo khách: %w", err)
	}
	return c, nil
}

func (s *Store) GetClient(ctx context.Context, clientID string) (store.Client, error) {
	c, err := scanClient(s.pool.QueryRow(ctx, `
		SELECT id, user_id, name, phone, email, note, created_at, updated_at
		FROM clients WHERE id = $1`, clientID))
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return store.Client{}, store.ErrNotFound
	}
	if err != nil {
		return store.Client{}, fmt.Errorf("đọc khách: %w", err)
	}
	return c, nil
}

func (s *Store) ListClients(ctx context.Context, userID, query string, limit int, before *store.ClientCursor) ([]store.Client, error) {
	var at *time.Time
	var id *string
	if before != nil {
		at, id = &before.CreatedAt, &before.ID
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, user_id, name, phone, email, note, created_at, updated_at
		FROM clients
		WHERE user_id = $1
		  AND NOT EXISTS (
		      SELECT 1 FROM unnest($5::text[]) AS word
		      WHERE strpos(`+foldSQL("name || ' ' || phone || ' ' || email || ' ' || note")+`, word) = 0)
		  AND ($2::timestamptz IS NULL OR (created_at, id) < ($2::timestamptz, $3::uuid))
		ORDER BY created_at DESC, id DESC
		LIMIT $4`,
		userID, at, id, store.ClampClientLimit(limit), store.SearchWords(query))
	if err != nil {
		if isInvalidUUID(err) {
			return nil, store.ErrInvalidCursor
		}
		return nil, fmt.Errorf("liệt kê khách: %w", err)
	}
	defer rows.Close()

	out := []store.Client{}
	for rows.Next() {
		c, err := scanClient(rows)
		if err != nil {
			return nil, fmt.Errorf("đọc dòng khách: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		if isInvalidUUID(err) {
			return nil, store.ErrInvalidCursor
		}
		return nil, fmt.Errorf("liệt kê khách: %w", err)
	}
	return out, nil
}

func (s *Store) UpdateClient(ctx context.Context, clientID, name, phone, email, note string) (store.Client, error) {
	var out store.Client
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		now := s.now()
		c, err := scanClient(tx.QueryRow(ctx, `
			UPDATE clients SET name = $2, phone = $3, email = $4, note = $5, updated_at = $6
			WHERE id = $1
			RETURNING id, user_id, name, phone, email, note, created_at, updated_at`,
			clientID, name, phone, email, note, now))
		if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
			return store.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("cập nhật khách: %w", err)
		}
		// Tên trên buổi chụp đã gắn đi theo sổ khách.
		if _, err := tx.Exec(ctx, `
			UPDATE sessions s SET client_name = $2
			FROM clients c WHERE c.id = $1 AND s.client_id = c.id AND s.user_id = c.user_id`,
			clientID, name); err != nil {
			return fmt.Errorf("đồng bộ tên khách trên buổi chụp: %w", err)
		}
		out = c
		return nil
	})
	return out, err
}

func (s *Store) DeleteClient(ctx context.Context, clientID string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM clients WHERE id = $1`, clientID)
	if err != nil {
		if isInvalidUUID(err) {
			return store.ErrNotFound
		}
		return fmt.Errorf("xoá khách: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) ListClientSessions(ctx context.Context, userID, clientID string) ([]store.SessionSummary, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, s.user_id, s.name, s.client_name, s.client_id, s.started_at, s.revision, s.look,
		       (SELECT count(*) FROM images i WHERE i.session_id = s.id AND i.deleted_at IS NULL)
		FROM sessions s
		WHERE s.user_id = $1 AND s.client_id = $2
		ORDER BY s.started_at DESC, s.id DESC`, userID, clientID)
	if err != nil {
		if isInvalidUUID(err) {
			return nil, store.ErrInvalidInput
		}
		return nil, fmt.Errorf("liệt kê buổi chụp của khách: %w", err)
	}
	defer rows.Close()

	out := []store.SessionSummary{}
	for rows.Next() {
		var sess store.SessionSummary
		var clientName, cid *string
		if err := rows.Scan(&sess.ID, &sess.UserID, &sess.Name, &clientName, &cid,
			&sess.StartedAt, &sess.Revision, &sess.Look, &sess.ShotCount); err != nil {
			return nil, fmt.Errorf("đọc dòng buổi chụp của khách: %w", err)
		}
		if clientName != nil {
			sess.ClientName = *clientName
		}
		if cid != nil {
			sess.ClientID = *cid
		}
		out = append(out, sess)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("liệt kê buổi chụp của khách: %w", err)
	}
	return out, nil
}

func (s *Store) CreateSessionWithClient(ctx context.Context, userID, name, clientName, clientID string, startedAt time.Time) (store.Session, error) {
	sess := store.Session{
		ID: ids.New(), UserID: userID, Name: name,
		ClientName: clientName, ClientID: clientID, StartedAt: startedAt,
	}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if clientID != "" {
			var cname string
			err := tx.QueryRow(ctx, `SELECT name FROM clients WHERE id = $1 AND user_id = $2`, clientID, userID).
				Scan(&cname)
			if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
				return fmt.Errorf("%w: clientId không thuộc tài khoản này", store.ErrInvalidInput)
			}
			if err != nil {
				return fmt.Errorf("đọc khách: %w", err)
			}
			sess.ClientName = cname
		} else {
			sess.ClientID = ""
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO sessions (id, user_id, name, client_name, client_id, started_at, revision)
			VALUES ($1, $2, $3, $4, $5, $6, 0)`,
			sess.ID, userID, name, nullIfEmpty(sess.ClientName), nullIfEmptyUUID(sess.ClientID), startedAt)
		return err
	})
	if err != nil {
		return store.Session{}, fmt.Errorf("tạo buổi chụp: %w", err)
	}
	return sess, nil
}

func (s *Store) UpdateSession(ctx context.Context, sessionID, name, clientName string, clientID *string) (store.Session, error) {
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var userID string
		err := tx.QueryRow(ctx, `SELECT user_id FROM sessions WHERE id = $1 FOR UPDATE`, sessionID).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
			return store.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("khoá buổi chụp: %w", err)
		}
		switch {
		case clientID == nil:
			_, err = tx.Exec(ctx, `UPDATE sessions SET name = $2, client_name = $3 WHERE id = $1`,
				sessionID, name, nullIfEmpty(clientName))
		case *clientID == "":
			_, err = tx.Exec(ctx, `UPDATE sessions SET name = $2, client_name = $3, client_id = NULL WHERE id = $1`,
				sessionID, name, nullIfEmpty(clientName))
		default:
			var cname string
			err = tx.QueryRow(ctx, `SELECT name FROM clients WHERE id = $1 AND user_id = $2`, *clientID, userID).Scan(&cname)
			if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
				return fmt.Errorf("%w: clientId không thuộc tài khoản này", store.ErrInvalidInput)
			}
			if err != nil {
				return fmt.Errorf("đọc khách: %w", err)
			}
			_, err = tx.Exec(ctx, `UPDATE sessions SET name = $2, client_name = $3, client_id = $4 WHERE id = $1`,
				sessionID, name, cname, *clientID)
		}
		if err != nil {
			return fmt.Errorf("đổi tên buổi chụp: %w", err)
		}
		return nil
	})
	if err != nil {
		return store.Session{}, err
	}
	return s.GetSession(ctx, sessionID)
}

func (s *Store) SetSessionClient(ctx context.Context, sessionID, clientID string) (store.Session, error) {
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var userID string
		err := tx.QueryRow(ctx, `SELECT user_id FROM sessions WHERE id = $1 FOR UPDATE`, sessionID).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
			return store.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("khoá buổi chụp: %w", err)
		}
		if clientID == "" {
			_, err = tx.Exec(ctx, `UPDATE sessions SET client_id = NULL WHERE id = $1`, sessionID)
			if err != nil {
				return fmt.Errorf("gỡ khách khỏi buổi chụp: %w", err)
			}
			return nil
		}
		var cname string
		err = tx.QueryRow(ctx, `SELECT name FROM clients WHERE id = $1 AND user_id = $2`, clientID, userID).Scan(&cname)
		if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
			return fmt.Errorf("%w: clientId không thuộc tài khoản này", store.ErrInvalidInput)
		}
		if err != nil {
			return fmt.Errorf("đọc khách: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE sessions SET client_id = $2, client_name = $3 WHERE id = $1`,
			sessionID, clientID, cname); err != nil {
			return fmt.Errorf("gắn khách vào buổi chụp: %w", err)
		}
		return nil
	})
	if err != nil {
		return store.Session{}, err
	}
	return s.GetSession(ctx, sessionID)
}
