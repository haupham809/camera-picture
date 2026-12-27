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
const presetCols = `id, user_id, name, version, body->'basic',
	body->'toneCurve', body->'toneCurveRed', body->'toneCurveGreen', body->'toneCurveBlue',
	created_at, updated_at`

func scanPreset(row pgx.Row) (preset.Preset, error) {
	var p preset.Preset
	err := row.Scan(&p.ID, &p.UserID, &p.Name, &p.Version, &p.Basic,
		&p.ToneCurve, &p.ToneCurveRed, &p.ToneCurveGreen, &p.ToneCurveBlue,
		&p.CreatedAt, &p.UpdatedAt)
	// pgx trả giờ theo múi giờ của tiến trình; JSON phải giống nhau trên mọi máy.
	p.CreatedAt, p.UpdatedAt = p.CreatedAt.UTC(), p.UpdatedAt.UTC()
	return p, err
}

func (r *PresetRepo) List(ctx context.Context, userID string) ([]preset.Preset, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+presetCols+` FROM presets
		WHERE user_id = $1 AND deleted_at IS NULL
		ORDER BY created_at, id`, userID)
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

func (r *PresetRepo) Create(ctx context.Context, p preset.Preset, l preset.LUT, maxPerUser int) error {
	// Phiên bản nằm trong chính JSON và nhân bản ra cột — xem migration 0001. Tên
	// thì KHÔNG lặp lại trong body, vì đổi tên sẽ khiến hai chỗ lệch nhau.
	var lut *protocol.PresetLUT
	if !p.IsLook() {
		lut = &protocol.PresetLUT{ID: p.ID, Amount: 1}
	} else {
		// Preset chỉnh màu không mang LUT; bỏ mọi thứ bên gọi lỡ đưa vào.
		l = preset.LUT{}
	}
	body, err := json.Marshal(struct {
		Version        int                 `json:"version"`
		LUT            *protocol.PresetLUT `json:"lut,omitempty"`
		Basic          map[string]float64  `json:"basic,omitempty"`
		ToneCurve      [][2]float64        `json:"toneCurve,omitempty"`
		ToneCurveRed   [][2]float64        `json:"toneCurveRed,omitempty"`
		ToneCurveGreen [][2]float64        `json:"toneCurveGreen,omitempty"`
		ToneCurveBlue  [][2]float64        `json:"toneCurveBlue,omitempty"`
	}{p.Version, lut, p.Basic, p.ToneCurve, p.ToneCurveRed, p.ToneCurveGreen, p.ToneCurveBlue})
	if err != nil {
		return fmt.Errorf("mã hoá preset: %w", err)
	}

	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		// Khoá dòng người dùng để tuần tự hoá đếm-rồi-chèn. NO KEY UPDATE thay vì
		// UPDATE để không chặn các lệnh chèn khác đang tham chiếu users qua khoá
		// ngoại, ví dụ một buổi chụp đang đẩy ảnh.
		if _, err := tx.Exec(ctx,
			`SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, p.UserID); err != nil {
			return fmt.Errorf("khoá người dùng: %w", err)
		}
		var n int
		if err := tx.QueryRow(ctx,
			`SELECT count(*) FROM presets WHERE user_id = $1 AND deleted_at IS NULL`,
			p.UserID).Scan(&n); err != nil {
			return fmt.Errorf("đếm preset: %w", err)
		}
		if n >= maxPerUser {
			return preset.ErrLimit
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO presets (id, user_id, name, version, body, created_at, updated_at,
			                     hald_png, hald_sha256)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			p.ID, p.UserID, p.Name, p.Version, body, p.CreatedAt, p.UpdatedAt,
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
		WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL
		RETURNING `+presetCols, id, userID, name, at))
	if err != nil {
		return preset.Preset{}, presetErr(err, "đổi tên preset")
	}
	return p, nil
}

func (r *PresetRepo) Delete(ctx context.Context, userID, id string, at time.Time) error {
	if !preset.ValidID(id) {
		return preset.ErrNotFound
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE presets SET deleted_at = $3, updated_at = $3
		WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL`, id, userID, at)
	if err != nil {
		return fmt.Errorf("xoá preset: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return preset.ErrNotFound
	}
	return nil
}

func (r *PresetRepo) LUTTag(ctx context.Context, userID, id string) (string, error) {
	if !preset.ValidID(id) {
		return "", preset.ErrNotFound
	}
	var sum *string
	var basic bool
	err := r.pool.QueryRow(ctx, `
		SELECT hald_sha256, (body ? 'basic' OR body ? 'toneCurve' OR body ? 'toneCurveRed' OR body ? 'toneCurveGreen' OR body ? 'toneCurveBlue') FROM presets
		WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL`,
		id, userID).Scan(&sum, &basic)
	if err != nil {
		return "", presetErr(err, "đọc dấu LUT")
	}
	if sum == nil {
		return "", missingLUT(basic)
	}
	return *sum, nil
}

func (r *PresetRepo) LUT(ctx context.Context, userID, id string) (preset.LUT, error) {
	if !preset.ValidID(id) {
		return preset.LUT{}, preset.ErrNotFound
	}
	var png []byte
	var sum *string
	var basic bool
	err := r.pool.QueryRow(ctx, `
		SELECT hald_png, hald_sha256, (body ? 'basic' OR body ? 'toneCurve' OR body ? 'toneCurveRed' OR body ? 'toneCurveGreen' OR body ? 'toneCurveBlue') FROM presets
		WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL`,
		id, userID).Scan(&png, &sum, &basic)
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
