package pg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/protocol"
)

// PresetRepo là bản Postgres của preset.Repo.
type PresetRepo struct {
	pool *pgxpool.Pool
}

func NewPresetRepo(pool *pgxpool.Pool) *PresetRepo {
	return &PresetRepo{pool: pool}
}

// presetCols cố ý không có hald_png. Xem preset.Preset.
const presetCols = `id, user_id, scope, name, version, body->'basic',
	body->'toneCurve', body->'toneCurveRed', body->'toneCurveGreen', body->'toneCurveBlue',
	created_at, updated_at`

func scanPreset(row pgx.Row) (preset.Preset, error) {
	var p preset.Preset
	var scope string
	err := row.Scan(&p.ID, &p.UserID, &scope, &p.Name, &p.Version, &p.Basic,
		&p.ToneCurve, &p.ToneCurveRed, &p.ToneCurveGreen, &p.ToneCurveBlue,
		&p.CreatedAt, &p.UpdatedAt)
	// pgx trả giờ theo múi giờ của tiến trình; JSON phải giống nhau trên mọi máy.
	p.CreatedAt, p.UpdatedAt = p.CreatedAt.UTC(), p.UpdatedAt.UTC()
	p.Scope = preset.Scope(scope)
	return p, err
}

func (r *PresetRepo) List(ctx context.Context, userID string) ([]preset.Preset, error) {
	return r.list(ctx, userID, preset.ScopePersonal)
}

func (r *PresetRepo) ListStudio(ctx context.Context, ownerID string) ([]preset.Preset, error) {
	return r.list(ctx, ownerID, preset.ScopeStudio)
}

func (r *PresetRepo) list(ctx context.Context, userID string, scope preset.Scope) ([]preset.Preset, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+presetCols+` FROM presets
		WHERE user_id = $1 AND scope = $2 AND deleted_at IS NULL
		ORDER BY created_at, id`, userID, string(scope))
	if err != nil {
		return nil, fmt.Errorf("liệt kê preset: %w", err)
	}
	defer rows.Close()

	out := []preset.Preset{}
	for rows.Next() {
		p, err := scanPreset(rows)
		if err != nil {
			return nil, fmt.Errorf("đọc preset: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("liệt kê preset: %w", err)
	}
	return out, nil
}

// marshalPresetBody dựng JSON của body; preset chỉnh màu không mang LUT trong body.
func marshalPresetBody(id string, p preset.Preset) ([]byte, error) {
	var lut *protocol.PresetLUT
	if !p.IsLook() {
		lut = &protocol.PresetLUT{ID: id, Amount: 1}
	}
	return json.Marshal(struct {
		Version        int                 `json:"version"`
		LUT            *protocol.PresetLUT `json:"lut,omitempty"`
		Basic          map[string]float64  `json:"basic,omitempty"`
		ToneCurve      [][2]float64        `json:"toneCurve,omitempty"`
		ToneCurveRed   [][2]float64        `json:"toneCurveRed,omitempty"`
		ToneCurveGreen [][2]float64        `json:"toneCurveGreen,omitempty"`
		ToneCurveBlue  [][2]float64        `json:"toneCurveBlue,omitempty"`
	}{p.Version, lut, p.Basic, p.ToneCurve, p.ToneCurveRed, p.ToneCurveGreen, p.ToneCurveBlue})
}

func (r *PresetRepo) Create(ctx context.Context, p preset.Preset, l preset.LUT, maxPerUser int) error {
	return r.create(ctx, p, l, preset.ScopePersonal, maxPerUser, 0)
}

func (r *PresetRepo) CreateStudio(ctx context.Context, p preset.Preset, l preset.LUT, maxCount int, maxBytes int64) error {
	return r.create(ctx, p, l, preset.ScopeStudio, maxCount, maxBytes)
}

func (r *PresetRepo) create(ctx context.Context, p preset.Preset, l preset.LUT, scope preset.Scope, maxCount int, maxBytes int64) error {
	// Phiên bản nằm trong chính JSON và nhân bản ra cột — xem migration 0001. Tên
	// thì KHÔNG lặp lại trong body, vì đổi tên sẽ khiến hai chỗ lệch nhau.
	if p.IsLook() {
		// Preset chỉnh màu không mang LUT; bỏ mọi thứ bên gọi lỡ đưa vào.
		l = preset.LUT{}
	}
	body, err := marshalPresetBody(p.ID, p)
	if err != nil {
		return fmt.Errorf("mã hoá preset: %w", err)
	}
	scope = preset.Scope(scope)

	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		// Khoá dòng người dùng để tuần tự hoá đếm-rồi-chèn. NO KEY UPDATE thay vì
		// UPDATE để không chặn các lệnh chèn khác đang tham chiếu users qua khoá
		// ngoại, ví dụ một buổi chụp đang đẩy ảnh.
		if _, err := tx.Exec(ctx,
			`SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, p.UserID); err != nil {
			return fmt.Errorf("khoá người dùng: %w", err)
		}
		var n int
		var used int64
		if err := tx.QueryRow(ctx, `
			SELECT count(*), COALESCE(sum(octet_length(hald_png)), 0)
			FROM presets
			WHERE user_id = $1 AND scope = $2 AND deleted_at IS NULL`,
			p.UserID, string(scope)).Scan(&n, &used); err != nil {
			return fmt.Errorf("đếm preset: %w", err)
		}
		if n >= maxCount || used+int64(len(l.PNG)) > maxBytes && maxBytes > 0 {
			return preset.ErrLimit
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO presets (id, user_id, scope, name, version, body, created_at, updated_at,
			                     hald_png, hald_sha256)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			p.ID, p.UserID, string(scope), p.Name, p.Version, body, p.CreatedAt, p.UpdatedAt,
			l.PNG, nullIfEmpty(l.SHA256)); err != nil {
			return fmt.Errorf("tạo preset: %w", err)
		}
		return nil
	})
}

func (r *PresetRepo) Rename(ctx context.Context, userID, id, name string, at time.Time) (preset.Preset, error) {
	if !preset.ValidID(id) {
		return preset.Preset{}, preset.ErrNotFound
	}
	p, err := scanPreset(r.pool.QueryRow(ctx, `
		UPDATE presets SET name = $3, updated_at = $4
		WHERE id = $1 AND user_id = $2 AND scope = 'personal' AND deleted_at IS NULL
		RETURNING `+presetCols, id, userID, name, at))
	if err != nil {
		return preset.Preset{}, presetErr(err, "đổi tên preset")
	}
	return p, nil
}

func (r *PresetRepo) UpdateStudio(ctx context.Context, ownerID, id, name string, p preset.Preset,
	l preset.LUT, replace bool, maxBytes int64, at time.Time) (preset.Preset, error) {
	if !preset.ValidID(id) {
		return preset.Preset{}, preset.ErrNotFound
	}
	var out preset.Preset
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, ownerID); err != nil {
			return fmt.Errorf("khoá người dùng: %w", err)
		}
		var one int
		err := tx.QueryRow(ctx, `
			SELECT 1 FROM presets
			WHERE id = $1 AND user_id = $2 AND scope = 'studio' AND deleted_at IS NULL
			FOR UPDATE`, id, ownerID).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			return preset.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("đọc preset studio: %w", err)
		}
		if !replace {
			out, err = scanPreset(tx.QueryRow(ctx, `
				UPDATE presets SET name = $3, updated_at = $4
				WHERE id = $1 AND user_id = $2 AND scope = 'studio' AND deleted_at IS NULL
				RETURNING `+presetCols, id, ownerID, name, at))
			if err != nil {
				return presetErr(err, "đổi tên preset studio")
			}
			return nil
		}
		if p.IsLook() {
			l = preset.LUT{}
		}
		var used int64
		if err := tx.QueryRow(ctx, `
			SELECT COALESCE(sum(octet_length(hald_png)), 0) FROM presets
			WHERE user_id = $1 AND scope = 'studio' AND deleted_at IS NULL AND id <> $2`,
			ownerID, id).Scan(&used); err != nil {
			return fmt.Errorf("đếm dung lượng preset studio: %w", err)
		}
		if maxBytes > 0 && used+int64(len(l.PNG)) > maxBytes {
			return preset.ErrLimit
		}
		body, err := marshalPresetBody(id, p)
		if err != nil {
			return fmt.Errorf("mã hoá preset: %w", err)
		}
		out, err = scanPreset(tx.QueryRow(ctx, `
			UPDATE presets SET name = $3, version = $4, body = $5, hald_png = $6,
			       hald_sha256 = $7, updated_at = $8
			WHERE id = $1 AND user_id = $2 AND scope = 'studio' AND deleted_at IS NULL
			RETURNING `+presetCols,
			id, ownerID, name, p.Version, body, l.PNG, nullIfEmpty(l.SHA256), at))
		if err != nil {
			return presetErr(err, "sửa preset studio")
		}
		return nil
	})
	return out, err
}

func (r *PresetRepo) Delete(ctx context.Context, userID, id string, at time.Time) error {
	return r.delete(ctx, userID, id, preset.ScopePersonal, at)
}

func (r *PresetRepo) DeleteStudio(ctx context.Context, ownerID, id string, at time.Time) error {
	return r.delete(ctx, ownerID, id, preset.ScopeStudio, at)
}

func (r *PresetRepo) delete(ctx context.Context, userID, id string, scope preset.Scope, at time.Time) error {
	if !preset.ValidID(id) {
		return preset.ErrNotFound
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE presets SET deleted_at = $3, updated_at = $3
		WHERE id = $1 AND user_id = $2 AND scope = $4 AND deleted_at IS NULL`,
		id, userID, at, string(scope))
	if err != nil {
		return fmt.Errorf("xoá preset: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return preset.ErrNotFound
	}
	return nil
}

func (r *PresetRepo) Publish(ctx context.Context, ownerID, id string, at time.Time, maxCount int, maxBytes int64) (preset.Preset, error) {
	if !preset.ValidID(id) {
		return preset.Preset{}, preset.ErrNotFound
	}
	var out preset.Preset
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		// Khoá người dùng để đếm-rồi-chuyển nguyên tử như CreateStudio.
		if _, err := tx.Exec(ctx,
			`SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, ownerID); err != nil {
			return fmt.Errorf("khoá người dùng: %w", err)
		}
		var scope string
		var ownBytes int64
		err := tx.QueryRow(ctx, `
			SELECT scope, COALESCE(octet_length(hald_png), 0) FROM presets
			WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL
			FOR UPDATE`, id, ownerID).Scan(&scope, &ownBytes)
		if errors.Is(err, pgx.ErrNoRows) {
			return preset.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("đọc preset để đăng: %w", err)
		}
		if scope == string(preset.ScopeStudio) {
			out, err = scanPreset(tx.QueryRow(ctx, `SELECT `+presetCols+` FROM presets WHERE id = $1`, id))
			if err != nil {
				return presetErr(err, "đọc preset studio")
			}
			return nil
		}
		var n int
		var used int64
		if err := tx.QueryRow(ctx, `
			SELECT count(*), COALESCE(sum(octet_length(hald_png)), 0) FROM presets
			WHERE user_id = $1 AND scope = 'studio' AND deleted_at IS NULL`,
			ownerID).Scan(&n, &used); err != nil {
			return fmt.Errorf("đếm preset studio: %w", err)
		}
		if n >= maxCount || maxBytes > 0 && used+ownBytes > maxBytes {
			return preset.ErrLimit
		}
		out, err = scanPreset(tx.QueryRow(ctx, `
			UPDATE presets SET scope = 'studio', updated_at = $3
			WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL
			RETURNING `+presetCols, id, ownerID, at))
		if err != nil {
			return presetErr(err, "đăng preset lên studio")
		}
		return nil
	})
	return out, err
}

func (r *PresetRepo) Unpublish(ctx context.Context, ownerID, id string, at time.Time) (preset.Preset, error) {
	if !preset.ValidID(id) {
		return preset.Preset{}, preset.ErrNotFound
	}
	var out preset.Preset
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var scope string
		err := tx.QueryRow(ctx, `
			SELECT scope FROM presets
			WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL
			FOR UPDATE`, id, ownerID).Scan(&scope)
		if errors.Is(err, pgx.ErrNoRows) {
			return preset.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("đọc preset để ngừng chia sẻ: %w", err)
		}
		if scope == string(preset.ScopeStudio) {
			out, err = scanPreset(tx.QueryRow(ctx, `
				UPDATE presets SET scope = 'personal', updated_at = $3
				WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL
				RETURNING `+presetCols, id, ownerID, at))
			if err != nil {
				return presetErr(err, "ngừng chia sẻ preset")
			}
			return nil
		}
		out, err = scanPreset(tx.QueryRow(ctx, `SELECT `+presetCols+` FROM presets WHERE id = $1`, id))
		if err != nil {
			return presetErr(err, "đọc preset cá nhân")
		}
		return nil
	})
	return out, err
}

func (r *PresetRepo) LUTTag(ctx context.Context, userID, id string) (string, error) {
	return r.lutTag(ctx, userID, id, "")
}

func (r *PresetRepo) LUTStudioTag(ctx context.Context, ownerID, id string) (string, error) {
	return r.lutTag(ctx, ownerID, id, string(preset.ScopeStudio))
}

func (r *PresetRepo) lutTag(ctx context.Context, userID, id, scope string) (string, error) {
	if !preset.ValidID(id) {
		return "", preset.ErrNotFound
	}
	q := `SELECT hald_sha256, (body ? 'basic' OR body ? 'toneCurve' OR body ? 'toneCurveRed' OR body ? 'toneCurveGreen' OR body ? 'toneCurveBlue') FROM presets
		WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL`
	args := []any{id, userID}
	if scope != "" {
		q += ` AND scope = $3`
		args = append(args, scope)
	}
	var sum *string
	var basic bool
	err := r.pool.QueryRow(ctx, q, args...).Scan(&sum, &basic)
	if err != nil {
		return "", presetErr(err, "đọc dấu LUT")
	}
	if sum == nil {
		return "", missingLUT(basic)
	}
	return *sum, nil
}

func (r *PresetRepo) LUT(ctx context.Context, userID, id string) (preset.LUT, error) {
	return r.lut(ctx, userID, id, "")
}

func (r *PresetRepo) LUTStudio(ctx context.Context, ownerID, id string) (preset.LUT, error) {
	return r.lut(ctx, ownerID, id, string(preset.ScopeStudio))
}

func (r *PresetRepo) lut(ctx context.Context, userID, id, scope string) (preset.LUT, error) {
	if !preset.ValidID(id) {
		return preset.LUT{}, preset.ErrNotFound
	}
	q := `SELECT hald_png, hald_sha256, (body ? 'basic' OR body ? 'toneCurve' OR body ? 'toneCurveRed' OR body ? 'toneCurveGreen' OR body ? 'toneCurveBlue') FROM presets
		WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL`
	args := []any{id, userID}
	if scope != "" {
		q += ` AND scope = $3`
		args = append(args, scope)
	}
	var png []byte
	var sum *string
	var basic bool
	err := r.pool.QueryRow(ctx, q, args...).Scan(&png, &sum, &basic)
	if err != nil {
		return preset.LUT{}, presetErr(err, "đọc LUT")
	}
	if sum == nil {
		return preset.LUT{}, missingLUT(basic)
	}
	return preset.LUT{PNG: png, SHA256: *sum}, nil
}

// missingLUT: dòng không có PNG hoặc là preset chỉnh màu (thanh và/hoặc đường
// cong), hoặc là dòng cũ từ trước migration 0003 — cái sau coi như không tồn tại.
func missingLUT(isLook bool) error {
	if isLook {
		return preset.ErrNoLUT
	}
	return preset.ErrNotFound
}

func (r *PresetRepo) Owns(ctx context.Context, userID, id string) (bool, error) {
	if !preset.ValidID(id) {
		return false, nil
	}
	var ok bool
	err := r.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM presets WHERE id = $1 AND user_id = $2)`,
		id, userID).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("kiểm tra chủ preset: %w", err)
	}
	return ok, nil
}

func presetErr(err error, op string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return preset.ErrNotFound
	}
	return fmt.Errorf("%s: %w", op, err)
}

var _ preset.Repo = (*PresetRepo)(nil)
