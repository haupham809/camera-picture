package pg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/recipe"
)

// RecipeRepo là bản Postgres của recipe.Repo.
type RecipeRepo struct {
	pool *pgxpool.Pool
}

func NewRecipeRepo(pool *pgxpool.Pool) *RecipeRepo { return &RecipeRepo{pool: pool} }

const recipeCols = `id, user_id, name, long_edge, quality, watermark, watermark_logo,
	filename_pattern, created_at, updated_at`

func scanRecipe(row pgx.Row) (recipe.Recipe, error) {
	var r recipe.Recipe
	var logo []byte
	err := row.Scan(&r.ID, &r.UserID, &r.Name, &r.LongEdge, &r.Quality, &r.Watermark,
		&logo, &r.FilenamePattern, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return recipe.Recipe{}, err
	}
	if len(logo) > 0 {
		var l recipe.LogoOptions
		if err := json.Unmarshal(logo, &l); err != nil {
			return recipe.Recipe{}, fmt.Errorf("giải mã logo công thức: %w", err)
		}
		r.WatermarkLogo = &l
	}
	// pgx trả giờ theo múi giờ của tiến trình; JSON phải giống nhau trên mọi máy.
	r.CreatedAt, r.UpdatedAt = r.CreatedAt.UTC(), r.UpdatedAt.UTC()
	return r, nil
}

func recipeErr(err error, op string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return recipe.ErrNotFound
	}
	return fmt.Errorf("%s: %w", op, err)
}

func (r *RecipeRepo) List(ctx context.Context, userID string) ([]recipe.Recipe, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+recipeCols+` FROM export_recipes
		WHERE user_id = $1
		ORDER BY created_at, id`, userID)
	if err != nil {
		return nil, fmt.Errorf("liệt kê công thức xuất: %w", err)
	}
	defer rows.Close()

	out := []recipe.Recipe{}
	for rows.Next() {
		item, err := scanRecipe(rows)
		if err != nil {
			return nil, fmt.Errorf("đọc công thức xuất: %w", err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("liệt kê công thức xuất: %w", err)
	}
	return out, nil
}

func (r *RecipeRepo) Get(ctx context.Context, userID, id string) (recipe.Recipe, error) {
	if !recipe.ValidID(id) {
		return recipe.Recipe{}, recipe.ErrNotFound
	}
	item, err := scanRecipe(r.pool.QueryRow(ctx, `
		SELECT `+recipeCols+` FROM export_recipes
		WHERE id = $1 AND user_id = $2`, id, userID))
	if err != nil {
		return recipe.Recipe{}, recipeErr(err, "đọc công thức xuất")
	}
	return item, nil
}

func (r *RecipeRepo) Create(ctx context.Context, item recipe.Recipe, maxPerUser int) error {
	var logo []byte
	if item.WatermarkLogo != nil {
		var err error
		if logo, err = json.Marshal(item.WatermarkLogo); err != nil {
			return fmt.Errorf("mã hoá logo công thức: %w", err)
		}
	}
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		// Khoá dòng người dùng để tuần tự hoá đếm-rồi-chèn. NO KEY UPDATE thay vì
		// UPDATE để không chặn các lệnh chèn khác đang tham chiếu users qua khoá ngoại.
		if _, err := tx.Exec(ctx,
			`SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, item.UserID); err != nil {
			return fmt.Errorf("khoá người dùng: %w", err)
		}
		var n int
		if err := tx.QueryRow(ctx,
			`SELECT count(*) FROM export_recipes WHERE user_id = $1`, item.UserID).Scan(&n); err != nil {
			return fmt.Errorf("đếm công thức xuất: %w", err)
		}
		if n >= maxPerUser {
			return recipe.ErrLimit
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO export_recipes (id, user_id, name, long_edge, quality, watermark,
			                            watermark_logo, filename_pattern, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			item.ID, item.UserID, item.Name, item.LongEdge, item.Quality, item.Watermark,
			nullJSON(logo), item.FilenamePattern, item.CreatedAt, item.UpdatedAt); err != nil {
			return fmt.Errorf("tạo công thức xuất: %w", err)
		}
		return nil
	})
}

func (r *RecipeRepo) Update(ctx context.Context, item recipe.Recipe) (recipe.Recipe, error) {
	if !recipe.ValidID(item.ID) {
		return recipe.Recipe{}, recipe.ErrNotFound
	}
	var logo []byte
	if item.WatermarkLogo != nil {
		var err error
		if logo, err = json.Marshal(item.WatermarkLogo); err != nil {
			return recipe.Recipe{}, fmt.Errorf("mã hoá logo công thức: %w", err)
		}
	}
	got, err := scanRecipe(r.pool.QueryRow(ctx, `
		UPDATE export_recipes SET
			name = $3, long_edge = $4, quality = $5, watermark = $6,
			watermark_logo = $7, filename_pattern = $8, updated_at = $9
		WHERE id = $1 AND user_id = $2
		RETURNING `+recipeCols,
		item.ID, item.UserID, item.Name, item.LongEdge, item.Quality, item.Watermark,
		nullJSON(logo), item.FilenamePattern, item.UpdatedAt))
	if err != nil {
		return recipe.Recipe{}, recipeErr(err, "cập nhật công thức xuất")
	}
	return got, nil
}

func (r *RecipeRepo) Delete(ctx context.Context, userID, id string) error {
	if !recipe.ValidID(id) {
		return recipe.ErrNotFound
	}
	tag, err := r.pool.Exec(ctx,
		`DELETE FROM export_recipes WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return fmt.Errorf("xoá công thức xuất: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return recipe.ErrNotFound
	}
	return nil
}

func nullJSON(b []byte) *string {
	if len(b) == 0 {
		return nil
	}
	s := string(b)
	return &s
}

var _ recipe.Repo = (*RecipeRepo)(nil)
