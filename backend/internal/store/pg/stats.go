package pg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
)

// sessionStatsSQL làm toàn bộ phép tổng hợp trong MỘT truy vấn: không có vòng
// lặp lấy từng ảnh về Go, nên buổi 5.000 ảnh vẫn chỉ một lượt đi-về và không giữ
// danh sách ảnh trong RAM. Chỉ tính ảnh chưa xoá; edit vắng mặt là
// rating 0 / không cờ / không loại.
//
// Cách đọc EXIF ở đây phải khớp từng trường hợp với memory/stats.go:
//   - lens/focal/shutter: chuỗi khác rỗng, giữ nguyên văn.
//   - iso: số JSON nguyên dương trong phạm vi int32; chuỗi "400", 400.5, 0 đều
//     tính là thiếu chứ không tự sửa.
//   - giờ chụp nhóm theo giờ UTC để kết quả không phụ thuộc timezone của phiên DB.
const sessionStatsSQL = `
WITH norm AS MATERIALIZED (
    SELECT
        i.captured_at,
        i.exif,
        COALESCE(e.rating, 0) AS rating,
        COALESCE(e.flagged, false) AS flagged,
        COALESCE(e.rejected, false) AS rejected,
        CASE WHEN jsonb_typeof(i.exif->'lens') = 'string' AND i.exif->>'lens' <> ''
             THEN i.exif->>'lens' END AS lens,
        CASE WHEN jsonb_typeof(i.exif->'focal') = 'string' AND i.exif->>'focal' <> ''
             THEN i.exif->>'focal' END AS focal,
        CASE WHEN jsonb_typeof(i.exif->'shutter') = 'string' AND i.exif->>'shutter' <> ''
             THEN i.exif->>'shutter' END AS shutter,
        CASE WHEN jsonb_typeof(i.exif->'iso') = 'number' THEN
            CASE WHEN (i.exif->>'iso')::numeric BETWEEN 1 AND 2147483647
                  AND (i.exif->>'iso')::numeric = trunc((i.exif->>'iso')::numeric)
                 THEN trunc((i.exif->>'iso')::numeric)::bigint::text
            END
        END AS iso
    FROM images i
    LEFT JOIN image_edits e ON e.image_id = i.id
    WHERE i.session_id = $1 AND i.deleted_at IS NULL
),
summary AS (
    SELECT
        count(*) AS total,
        count(*) FILTER (WHERE NOT rejected) AS kept,
        count(*) FILTER (WHERE rejected) AS rejected,
        count(*) FILTER (WHERE flagged) AS flagged,
        count(*) FILTER (WHERE exif = '{}'::jsonb) AS no_exif,
        count(*) FILTER (WHERE lens IS NULL) AS missing_lens,
        count(*) FILTER (WHERE focal IS NULL) AS missing_focal,
        count(*) FILTER (WHERE iso IS NULL) AS missing_iso,
        count(*) FILTER (WHERE shutter IS NULL) AS missing_shutter
    FROM norm
),
hours AS (
    SELECT lpad(g::text, 2, '0') AS value, COALESCE(b.c, 0) AS c
    FROM generate_series(0, 23) AS g
    LEFT JOIN (
        SELECT extract(hour FROM captured_at AT TIME ZONE 'UTC')::int AS hour, count(*) AS c
        FROM norm GROUP BY 1
    ) b ON b.hour = g
),
ratings AS (
    SELECT g::text AS value, COALESCE(b.c, 0) AS c
    FROM generate_series(0, 5) AS g
    LEFT JOIN (
        SELECT rating, count(*) AS c FROM norm GROUP BY rating
    ) b ON b.rating = g
),
lenses AS (SELECT lens AS value, count(*) AS c FROM norm WHERE lens IS NOT NULL GROUP BY lens),
focals AS (SELECT focal AS value, count(*) AS c FROM norm WHERE focal IS NOT NULL GROUP BY focal),
isos AS (SELECT iso AS value, count(*) AS c FROM norm WHERE iso IS NOT NULL GROUP BY iso),
shutters AS (SELECT shutter AS value, count(*) AS c FROM norm WHERE shutter IS NOT NULL GROUP BY shutter)
SELECT
    s.total, s.kept, s.rejected, s.flagged,
    s.no_exif, s.missing_lens, s.missing_focal, s.missing_iso, s.missing_shutter,
    (SELECT COALESCE(jsonb_agg(jsonb_build_object('value', value, 'count', c)
                               ORDER BY value COLLATE "C"), '[]'::jsonb) FROM hours)::text,
    (SELECT COALESCE(jsonb_agg(jsonb_build_object('value', value, 'count', c)
                               ORDER BY value COLLATE "C"), '[]'::jsonb) FROM ratings)::text,
    (SELECT COALESCE(jsonb_agg(jsonb_build_object('value', value, 'count', c)
                               ORDER BY c DESC, value COLLATE "C"), '[]'::jsonb) FROM lenses)::text,
    (SELECT COALESCE(jsonb_agg(jsonb_build_object('value', value, 'count', c)
                               ORDER BY c DESC, value COLLATE "C"), '[]'::jsonb) FROM focals)::text,
    (SELECT COALESCE(jsonb_agg(jsonb_build_object('value', value, 'count', c)
                               ORDER BY c DESC, value COLLATE "C"), '[]'::jsonb) FROM isos)::text,
    (SELECT COALESCE(jsonb_agg(jsonb_build_object('value', value, 'count', c)
                               ORDER BY c DESC, value COLLATE "C"), '[]'::jsonb) FROM shutters)::text
FROM summary s
WHERE EXISTS (SELECT 1 FROM sessions WHERE id = $1)`

// SessionStats trả thống kê của một buổi chụp trong đúng một truy vấn SQL.
func (s *Store) SessionStats(ctx context.Context, sessionID string) (protocol.SessionStats, error) {
	var out protocol.SessionStats
	var byHour, byRating, byLens, byFocal, byISO, byShutter string

	err := s.pool.QueryRow(ctx, sessionStatsSQL, sessionID).Scan(
		&out.Total, &out.Kept, &out.Rejected, &out.Flagged,
		&out.Missing.NoEXIF, &out.Missing.Lens, &out.Missing.Focal, &out.Missing.ISO, &out.Missing.Shutter,
		&byHour, &byRating, &byLens, &byFocal, &byISO, &byShutter,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return protocol.SessionStats{}, store.ErrNotFound
	}
	if err != nil {
		if isInvalidUUID(err) {
			return protocol.SessionStats{}, store.ErrNotFound
		}
		return protocol.SessionStats{}, fmt.Errorf("đọc thống kê buổi chụp: %w", err)
	}

	out.SessionID = sessionID
	if out.Total > 0 {
		out.KeepRate = float64(out.Kept) / float64(out.Total)
	}
	for _, b := range []struct {
		src string
		dst *[]protocol.StatBucket
	}{
		{byHour, &out.ByHour}, {byRating, &out.ByRating},
		{byLens, &out.ByLens}, {byFocal, &out.ByFocal},
		{byISO, &out.ByISO}, {byShutter, &out.ByShutter},
	} {
		if err := json.Unmarshal([]byte(b.src), b.dst); err != nil {
			return protocol.SessionStats{}, fmt.Errorf("đọc thống kê buổi chụp: %w", err)
		}
		if *b.dst == nil {
			*b.dst = []protocol.StatBucket{}
		}
	}
	return out, nil
}
