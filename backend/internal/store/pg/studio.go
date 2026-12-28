package pg

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/hauph/camera/backend/internal/store"
)

func scanStudioMember(row interface{ Scan(...any) error }) (store.StudioMember, error) {
	var m store.StudioMember
	var role string
	if err := row.Scan(&m.StudioOwnerID, &m.UserID, &role, &m.CreatedAt, &m.UpdatedAt); err != nil {
		return store.StudioMember{}, err
	}
	m.Role = store.StudioRole(role)
	return m, nil
}

func scanStudioInvite(row interface{ Scan(...any) error }) (store.StudioInvite, error) {
	var inv store.StudioInvite
	var role string
	if err := row.Scan(&inv.ID, &inv.StudioOwnerID, &role, &inv.TokenHash, &inv.CreatedBy,
		&inv.MaxUses, &inv.Uses, &inv.ExpiresAt, &inv.CreatedAt, &inv.RevokedAt); err != nil {
		return store.StudioInvite{}, err
	}
	inv.Role = store.StudioRole(role)
	return inv, nil
}

const studioMemberCols = `studio_owner_id, user_id, role, created_at, updated_at`
const studioInviteCols = `id, studio_owner_id, role, token_hash, created_by, max_uses, uses, expires_at, created_at, revoked_at`

func (s *Store) GetStudioMember(ctx context.Context, studioOwnerID, userID string) (store.StudioMember, error) {
	m, err := scanStudioMember(s.pool.QueryRow(ctx,
		`SELECT `+studioMemberCols+` FROM studio_members WHERE studio_owner_id = $1 AND user_id = $2`,
		studioOwnerID, userID))
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return store.StudioMember{}, store.ErrNotFound
	}
	if err != nil {
		return store.StudioMember{}, fmt.Errorf("đọc thành viên studio: %w", err)
	}
	return m, nil
}

func (s *Store) ListStudioMembers(ctx context.Context, studioOwnerID string) ([]store.StudioMember, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+studioMemberCols+` FROM studio_members WHERE studio_owner_id = $1 ORDER BY created_at, user_id`,
		studioOwnerID)
	if err != nil {
		if isInvalidUUID(err) {
			return []store.StudioMember{}, nil
		}
		return nil, fmt.Errorf("liệt kê thành viên studio: %w", err)
	}
	defer rows.Close()
	out := []store.StudioMember{}
	for rows.Next() {
		m, err := scanStudioMember(rows)
		if err != nil {
			return nil, fmt.Errorf("đọc thành viên studio: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) ListStudioMembershipsOfUser(ctx context.Context, userID string) ([]store.StudioMember, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+studioMemberCols+` FROM studio_members WHERE user_id = $1 ORDER BY studio_owner_id, user_id`,
		userID)
	if err != nil {
		if isInvalidUUID(err) {
			return []store.StudioMember{}, nil
		}
		return nil, fmt.Errorf("liệt kê studio của người dùng: %w", err)
	}
	defer rows.Close()
	out := []store.StudioMember{}
	for rows.Next() {
		m, err := scanStudioMember(rows)
		if err != nil {
			return nil, fmt.Errorf("đọc thành viên studio: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) CreateStudioInvite(ctx context.Context, inv store.StudioInvite, maxActive int) error {
	if err := inv.Validate(); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM users WHERE id = $1`, inv.StudioOwnerID).Scan(&one); err != nil {
			if isInvalidUUID(err) || errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: tài khoản tạo lời mời không tồn tại", store.ErrInvalidInput)
			}
			return fmt.Errorf("kiểm tài khoản tạo lời mời: %w", err)
		}
		if maxActive > 0 {
			var n int
			if err := tx.QueryRow(ctx, `
				SELECT count(*) FROM studio_invites
				WHERE studio_owner_id = $1 AND revoked_at IS NULL AND expires_at > $2 AND uses < max_uses`,
				inv.StudioOwnerID, inv.CreatedAt).Scan(&n); err != nil {
				return fmt.Errorf("đếm lời mời: %w", err)
			}
			if n >= maxActive {
				return fmt.Errorf("%w: đã đạt giới hạn lời mời còn hiệu lực", store.ErrConflict)
			}
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO studio_invites (id, studio_owner_id, role, token_hash, created_by,
			                            max_uses, uses, expires_at, created_at, revoked_at)
			VALUES ($1, $2, $3, $4, $5, $6, 0, $7, $8, NULL)`,
			inv.ID, inv.StudioOwnerID, string(inv.Role), inv.TokenHash, inv.CreatedBy,
			inv.MaxUses, inv.ExpiresAt, inv.CreatedAt)
		if err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: id hoặc token lời mời đã tồn tại", store.ErrConflict)
			}
			return fmt.Errorf("tạo lời mời: %w", err)
		}
		return nil
	})
}

func (s *Store) ListStudioInvites(ctx context.Context, studioOwnerID string) ([]store.StudioInvite, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+studioInviteCols+` FROM studio_invites WHERE studio_owner_id = $1
		 ORDER BY created_at DESC, id DESC`, studioOwnerID)
	if err != nil {
		if isInvalidUUID(err) {
			return []store.StudioInvite{}, nil
		}
		return nil, fmt.Errorf("liệt kê lời mời: %w", err)
	}
	defer rows.Close()
	out := []store.StudioInvite{}
	for rows.Next() {
		inv, err := scanStudioInvite(rows)
		if err != nil {
			return nil, fmt.Errorf("đọc lời mời: %w", err)
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

func (s *Store) RevokeStudioInvite(ctx context.Context, studioOwnerID, inviteID string, at time.Time) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE studio_invites SET revoked_at = COALESCE(revoked_at, $3)
		WHERE id = $1 AND studio_owner_id = $2`, inviteID, studioOwnerID, at)
	if err != nil {
		if isInvalidUUID(err) {
			return store.ErrNotFound
		}
		return fmt.Errorf("thu hồi lời mời: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) AcceptStudioInvite(ctx context.Context, tokenHash []byte, userID string, now time.Time) (store.StudioMember, error) {
	var out store.StudioMember
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Khoá dòng người dùng để hai lời mời khác nhau tới cùng lúc không cùng thêm
		// một người vào hai studio, rồi mới khoá dòng lời mời để trừ lượt dùng.
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&one); err != nil {
			if isInvalidUUID(err) || errors.Is(err, pgx.ErrNoRows) {
				return store.ErrNotFound
			}
			return fmt.Errorf("khoá người nhận lời mời: %w", err)
		}
		inv, err := scanStudioInvite(tx.QueryRow(ctx,
			`SELECT `+studioInviteCols+` FROM studio_invites WHERE token_hash = $1 FOR UPDATE`, tokenHash))
		if errors.Is(err, pgx.ErrNoRows) {
			return store.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("đọc lời mời: %w", err)
		}
		if inv.RevokedAt != nil || !now.Before(inv.ExpiresAt) {
			return store.ErrNotFound
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO studio_members (studio_owner_id, user_id, role, created_at, updated_at)
			VALUES ($1, $1, 'owner', $2, $2) ON CONFLICT DO NOTHING`, inv.StudioOwnerID, now); err != nil {
			return fmt.Errorf("ghi tài khoản gốc vào studio: %w", err)
		}
		existing, err := scanStudioMember(tx.QueryRow(ctx,
			`SELECT `+studioMemberCols+` FROM studio_members WHERE studio_owner_id = $1 AND user_id = $2`,
			inv.StudioOwnerID, userID))
		if err == nil {
			out = existing
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("đọc thành viên hiện có: %w", err)
		}
		if inv.Uses >= inv.MaxUses {
			return fmt.Errorf("%w: lời mời đã hết lượt", store.ErrConflict)
		}
		var inOther int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM studio_members
			WHERE user_id = $1 AND studio_owner_id <> $2 AND studio_owner_id <> $1`,
			userID, inv.StudioOwnerID).Scan(&inOther); err != nil {
			if isInvalidUUID(err) {
				inOther = 0
			} else {
				return fmt.Errorf("kiểm studio khác của người dùng: %w", err)
			}
		}
		if inOther > 0 {
			return fmt.Errorf("%w: tài khoản đã ở một studio khác", store.ErrConflict)
		}
		var ownMembers int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM studio_members WHERE studio_owner_id = $1 AND user_id <> $1`,
			userID).Scan(&ownMembers); err != nil {
			if !isInvalidUUID(err) {
				return fmt.Errorf("kiểm studio riêng của người dùng: %w", err)
			}
		}
		if ownMembers > 0 {
			return fmt.Errorf("%w: studio riêng của tài khoản đã có thành viên", store.ErrConflict)
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM studio_members WHERE studio_owner_id = $1`,
			inv.StudioOwnerID).Scan(&n); err != nil {
			return fmt.Errorf("đếm thành viên: %w", err)
		}
		if n >= store.MaxStudioMembers {
			return fmt.Errorf("%w: studio đã đủ %d thành viên", store.ErrConflict, store.MaxStudioMembers)
		}
		tag, err := tx.Exec(ctx, `
			UPDATE studio_invites SET uses = uses + 1
			WHERE id = $1 AND uses < max_uses AND revoked_at IS NULL AND expires_at > $2`,
			inv.ID, now)
		if err != nil {
			return fmt.Errorf("tiêu lượt lời mời: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return fmt.Errorf("%w: lời mời đã hết lượt", store.ErrConflict)
		}
		m, err := scanStudioMember(tx.QueryRow(ctx, `
			INSERT INTO studio_members (studio_owner_id, user_id, role, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $4)
			RETURNING `+studioMemberCols,
			inv.StudioOwnerID, userID, string(inv.Role), now))
		if err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: đã là thành viên studio", store.ErrConflict)
			}
			return fmt.Errorf("thêm thành viên studio: %w", err)
		}
		out = m
		return nil
	})
	if err != nil {
		return store.StudioMember{}, err
	}
	return out, nil
}

func studioValidUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// loadStudioMembersTx khoá và đọc mọi thành viên của studio; bảo đảm tài khoản
// gốc có dòng tường minh trước khi đổi vai trò hay xoá.
func loadStudioMembersTx(ctx context.Context, tx pgx.Tx, studioOwnerID string, now time.Time) (map[string]store.StudioMember, error) {
	if !studioValidUUID(studioOwnerID) {
		return nil, store.ErrNotFound
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO studio_members (studio_owner_id, user_id, role, created_at, updated_at)
		VALUES ($1, $1, 'owner', $2, $2) ON CONFLICT DO NOTHING`, studioOwnerID, now); err != nil {
		return nil, fmt.Errorf("neo tài khoản gốc vào studio: %w", err)
	}
	rows, err := tx.Query(ctx,
		`SELECT `+studioMemberCols+` FROM studio_members WHERE studio_owner_id = $1 FOR UPDATE`, studioOwnerID)
	if err != nil {
		if isInvalidUUID(err) {
			return nil, store.ErrNotFound
		}
		return nil, fmt.Errorf("khoá thành viên studio: %w", err)
	}
	defer rows.Close()
	out := map[string]store.StudioMember{}
	for rows.Next() {
		m, err := scanStudioMember(rows)
		if err != nil {
			return nil, fmt.Errorf("đọc thành viên studio: %w", err)
		}
		out[m.UserID] = m
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func studioRoleOf(members map[string]store.StudioMember, studioOwnerID, actorID string) (store.StudioRole, bool) {
	if m, ok := members[actorID]; ok {
		return m.Role, true
	}
	if actorID == studioOwnerID {
		return store.StudioRoleOwner, true
	}
	return "", false
}

func studioOwners(members map[string]store.StudioMember) int {
	n := 0
	for _, m := range members {
		if m.Role == store.StudioRoleOwner {
			n++
		}
	}
	return n
}

func (s *Store) SetStudioMemberRole(ctx context.Context, studioOwnerID, actorID, targetID string, role store.StudioRole, at time.Time) error {
	if !role.Valid() {
		return fmt.Errorf("%w: vai trò không hợp lệ", store.ErrInvalidInput)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		members, err := loadStudioMembersTx(ctx, tx, studioOwnerID, at)
		if err != nil {
			return err
		}
		actorRole, ok := studioRoleOf(members, studioOwnerID, actorID)
		if !ok || actorRole != store.StudioRoleOwner {
			return store.ErrForbidden
		}
		target, ok := members[targetID]
		if !ok {
			return store.ErrNotFound
		}
		if targetID == actorID {
			return fmt.Errorf("%w: không tự đổi vai trò của mình — hãy dùng chuyển quyền chủ", store.ErrInvalidInput)
		}
		if target.Role == role {
			return nil
		}
		if target.Role == store.StudioRoleOwner && role != store.StudioRoleOwner && studioOwners(members) <= 1 {
			return fmt.Errorf("%w: studio phải còn ít nhất một chủ", store.ErrConflict)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE studio_members SET role = $3, updated_at = $4
			WHERE studio_owner_id = $1 AND user_id = $2`,
			studioOwnerID, targetID, string(role), at); err != nil {
			return fmt.Errorf("đổi vai trò thành viên: %w", err)
		}
		return nil
	})
}

func (s *Store) RemoveStudioMember(ctx context.Context, studioOwnerID, actorID, targetID string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		members, err := loadStudioMembersTx(ctx, tx, studioOwnerID, s.now())
		if err != nil {
			return err
		}
		actorRole, ok := studioRoleOf(members, studioOwnerID, actorID)
		if !ok || actorRole != store.StudioRoleOwner {
			return store.ErrForbidden
		}
		target, ok := members[targetID]
		if !ok {
			return store.ErrNotFound
		}
		if targetID == studioOwnerID {
			return fmt.Errorf("%w: không thể xoá tài khoản gốc của studio", store.ErrConflict)
		}
		if target.Role == store.StudioRoleOwner && studioOwners(members) <= 1 {
			return fmt.Errorf("%w: studio phải còn ít nhất một chủ", store.ErrConflict)
		}
		if _, err := tx.Exec(ctx,
			`DELETE FROM studio_members WHERE studio_owner_id = $1 AND user_id = $2`,
			studioOwnerID, targetID); err != nil {
			return fmt.Errorf("xoá thành viên studio: %w", err)
		}
		if len(members) == 2 {
			if anchor, ok := members[studioOwnerID]; ok && anchor.Role == store.StudioRoleOwner {
				if _, err := tx.Exec(ctx,
					`DELETE FROM studio_members WHERE studio_owner_id = $1 AND user_id = $1`,
					studioOwnerID); err != nil {
					return fmt.Errorf("gỡ dòng tài khoản gốc: %w", err)
				}
			}
		}
		return nil
	})
}

func (s *Store) TransferStudioOwnership(ctx context.Context, studioOwnerID, actorID, targetID string, at time.Time) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		members, err := loadStudioMembersTx(ctx, tx, studioOwnerID, at)
		if err != nil {
			return err
		}
		actorRole, ok := studioRoleOf(members, studioOwnerID, actorID)
		if !ok || actorRole != store.StudioRoleOwner {
			return store.ErrForbidden
		}
		if targetID == actorID {
			return fmt.Errorf("%w: không thể chuyển quyền chủ cho chính mình", store.ErrInvalidInput)
		}
		if _, ok := members[targetID]; !ok {
			return store.ErrNotFound
		}
		if _, err := tx.Exec(ctx, `
			UPDATE studio_members SET role = 'owner', updated_at = $3
			WHERE studio_owner_id = $1 AND user_id = $2`,
			studioOwnerID, targetID, at); err != nil {
			return fmt.Errorf("nhận vai trò chủ: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE studio_members SET role = 'editor', updated_at = $3
			WHERE studio_owner_id = $1 AND user_id = $2`,
			studioOwnerID, actorID, at); err != nil {
			return fmt.Errorf("hạ vai trò người chuyển: %w", err)
		}
		return nil
	})
}
