package pg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/delivery"
)

// DeliveryRepo là bản Postgres của delivery.Repo.
type DeliveryRepo struct {
	pool *pgxpool.Pool
}

func NewDeliveryRepo(pool *pgxpool.Pool) *DeliveryRepo {
	return &DeliveryRepo{pool: pool}
}

func (r *DeliveryRepo) Get(ctx context.Context, userID string) (delivery.Profile, error) {
	var raw []byte
	err := r.pool.QueryRow(ctx,
		`SELECT profile FROM delivery_profiles WHERE user_id = $1`, userID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return delivery.Profile{}, delivery.ErrNotFound
	}
	if err != nil {
		return delivery.Profile{}, fmt.Errorf("đọc hồ sơ giao ảnh: %w", err)
	}
	var p delivery.Profile
	if err := json.Unmarshal(raw, &p); err != nil {
		return delivery.Profile{}, fmt.Errorf("giải mã hồ sơ giao ảnh: %w", err)
	}
	return p, nil
}

func (r *DeliveryRepo) Put(ctx context.Context, userID string, p delivery.Profile) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("mã hoá hồ sơ giao ảnh: %w", err)
	}
	if _, err := r.pool.Exec(ctx, `
		INSERT INTO delivery_profiles (user_id, profile, updated_at)
		VALUES ($1, $2, now())
		ON CONFLICT (user_id) DO UPDATE
		SET profile = EXCLUDED.profile, updated_at = now()`, userID, raw); err != nil {
		return fmt.Errorf("lưu hồ sơ giao ảnh: %w", err)
	}
	return nil
}

var _ delivery.Repo = (*DeliveryRepo)(nil)
