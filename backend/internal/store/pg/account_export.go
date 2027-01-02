package pg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/jackc/pgx/v5"

	"github.com/hauph/camera/backend/internal/account"
)

// exportSection là một mục trong file dữ liệu cá nhân.
//
// Liệt kê TỪNG cột thay vì SELECT *: một cột bí mật thêm sau này không được tự lọt vào
// file. Bảng nào chưa có mặt ở đây thì TestExportCoversEveryTable bắt phải quyết định.
type exportSection struct {
	name string
	// single: một object (hoặc null) thay vì mảng.
	single bool
	// sql nhận $1 là userID và trả đúng một cột JSON dạng chữ.
	sql string
}

// exportRow bọc một truy vấn để mỗi dòng thành một object JSON.
func exportRow(q string) string { return `SELECT row_to_json(t)::text FROM (` + q + `) t` }

// Không ORDER BY ở các bảng theo từng ảnh: sắp vài trăm nghìn dòng jsonb là ghi ra đĩa cả
// một lượt trước khi gửi được byte đầu tiên.
var exportSections = []exportSection{
	{"account", true, exportRow(`
		SELECT id, email, email_verified AS "emailVerified", name, created_at AS "createdAt"
		FROM users WHERE id = $1`)},
	{"signInMethods", false, exportRow(`
		SELECT provider, subject, email, created_at AS "createdAt"
		FROM identities WHERE user_id = $1 ORDER BY created_at`)},
	{"twoFactor", true, exportRow(`
		SELECT confirmed_at IS NOT NULL AS enabled, confirmed_at AS "enabledAt"
		FROM auth_totp WHERE user_id = $1`)},
	{"signedInDevices", false, exportRow(`
		SELECT user_agent AS "userAgent", created_at AS "createdAt", expires_at AS "expiresAt"
		FROM sessions_auth WHERE user_id = $1 ORDER BY created_at`)},
	{"storage", false, exportRow(`
		SELECT provider, root_folder_id AS "driveFolderId", linked_at AS "linkedAt", revoked_at AS "revokedAt"
		FROM storage_links WHERE user_id = $1 ORDER BY linked_at`)},
	{"storageUsage", true, exportRow(`
		SELECT used_bytes AS "usedBytes" FROM storage_usage WHERE user_id = $1`)},
	{"purchases", false, exportRow(`
		SELECT platform, transaction_id AS "transactionId", product_id AS "productId",
		       storage_bytes AS "storageBytes", expires_at AS "expiresAt", revoked, created_at AS "createdAt"
		FROM entitlements WHERE user_id = $1 ORDER BY created_at`)},
	{"deliveryProfile", true, `SELECT profile::text FROM delivery_profiles WHERE user_id = $1`},
	{"watermarkLogo", true, exportRow(`
		SELECT width, height, encode(png, 'base64') AS "pngBase64", updated_at AS "updatedAt"
		FROM user_watermark_logos WHERE user_id = $1`)},
	{"albumBranding", true, exportRow(`
		SELECT studio_name AS "studioName", accent, greeting,
		       logo_width AS "logoWidth", logo_height AS "logoHeight",
		       encode(logo_png, 'base64') AS "logoPngBase64", logo_updated_at AS "logoUpdatedAt",
		       cover_width AS "coverWidth", cover_height AS "coverHeight",
		       encode(cover_png, 'base64') AS "coverPngBase64", cover_updated_at AS "coverUpdatedAt",
		       updated_at AS "updatedAt"
		FROM album_branding WHERE user_id = $1`)},
	{"cameras", false, exportRow(`
		SELECT id, manufacturer, model, firmware, transport, capabilities, last_seen_at AS "lastSeenAt"
		FROM cameras WHERE user_id = $1 ORDER BY id`)},
	{"presets", false, exportRow(`
		SELECT id, name, scope, version, body, hald_png IS NOT NULL AS "hasLut", created_at AS "createdAt",
		       updated_at AS "updatedAt", deleted_at AS "deletedAt"
		FROM presets WHERE user_id = $1 ORDER BY created_at, id`)},
	{"clients", false, exportRow(`
		SELECT id, name, phone, email, note, created_at AS "createdAt", updated_at AS "updatedAt"
		FROM clients WHERE user_id = $1 ORDER BY created_at, id`)},
	{"exportRecipes", false, exportRow(`
		SELECT id, name, long_edge AS "longEdge", quality, watermark, watermark_logo AS "watermarkLogo",
		       filename_pattern AS "filenamePattern", created_at AS "createdAt", updated_at AS "updatedAt"
		FROM export_recipes WHERE user_id = $1 ORDER BY created_at, id`)},
	{"sessions", false, exportRow(`
		SELECT id, name, client_id AS "clientId", client_name AS "clientName", started_at AS "startedAt", ended_at AS "endedAt",
		       look, created_at AS "createdAt", updated_at AS "updatedAt"
		FROM sessions WHERE user_id = $1 ORDER BY started_at, id`)},
	{"images", false, exportRow(`
		SELECT i.id, i.session_id AS "sessionId", i.client_id AS "clientId", i.filename, i.format,
		       i.byte_size AS "byteSize", i.captured_at AS "capturedAt", i.is_raw AS "isRaw",
		       COALESCE(i.camera_id::text, i.camera_ref) AS "cameraId", i.exif, i.look,
		       i.created_at AS "createdAt", i.deleted_at AS "deletedAt",
		       (SELECT row_to_json(x) FROM (
		           SELECT e.preset_id AS "presetId", e.overrides, e.rating, e.flagged, e.rejected,
		                  e.updated_by_device AS "updatedByDevice", e.updated_at AS "updatedAt"
		           FROM image_edits e WHERE e.image_id = i.id) x) AS edit,
		       (SELECT COALESCE(json_agg(x), '[]') FROM (
		           SELECT a.tier, a.provider, a.byte_size AS "byteSize", a.width, a.height,
		                  CASE WHEN a.provider = 'google_drive' THEN a.storage_key END AS "driveFileId",
		                  a.created_at AS "createdAt"
		           FROM image_assets a WHERE a.image_id = i.id ORDER BY a.tier) x) AS files
		FROM images i JOIN sessions s ON s.id = i.session_id WHERE s.user_id = $1`)},
	{"editHistory", false, exportRow(`
		SELECT h.image_id AS "imageId", h.revision, h.preset_id AS "presetId", h.overrides, h.rating,
		       h.flagged, h.rejected, h.updated_by_device AS "updatedByDevice", h.recorded_at AS "recordedAt"
		FROM image_edit_history h JOIN images i ON i.id = h.image_id JOIN sessions s ON s.id = i.session_id
		WHERE s.user_id = $1`)},
	{"photoAnalysis", false, exportRow(`
		SELECT r.image_id AS "imageId", r.kind, r.status, r.params, r.updated_at AS "updatedAt"
		FROM ai_results r JOIN images i ON i.id = r.image_id JOIN sessions s ON s.id = i.session_id
		WHERE s.user_id = $1`)},
	{"exportJobs", false, exportRow(`
		SELECT j.kind, j.status, j.session_id AS "sessionId", j.image_id AS "imageId",
		       j.payload AS options, j.created_at AS "createdAt"
		FROM jobs j JOIN sessions s ON s.id = j.session_id WHERE s.user_id = $1`)},
	{"shares", false, exportRow(`
		SELECT g.id, g.session_id AS "sessionId", g.title, g.password_hash IS NOT NULL AS "hasPassword",
		       g.min_rating AS "minRating", g.flagged_only AS "flaggedOnly", g.show_filenames AS "showFilenames",
		       g.graded, g.watermark, g.allow_download AS "allowDownload", g.receipt_enabled AS "receiptEnabled",
		       w.position AS "logoPosition",
		       g.created_at AS "createdAt", g.expires_at AS "expiresAt", g.revoked_at AS "revokedAt"
		FROM gallery_shares g LEFT JOIN share_watermarks w ON w.share_id = g.id
		WHERE g.owner_id = $1 ORDER BY g.created_at, g.id`)},
	{"clientFavourites", false, exportRow(`
		SELECT f.share_id AS "shareId", f.image_id AS "imageId", f.created_at AS "createdAt"
		FROM gallery_favourites f JOIN gallery_shares g ON g.id = f.share_id WHERE g.owner_id = $1`)},
	{"clientComments", false, exportRow(`
		SELECT c.share_id AS "shareId", c.image_id AS "imageId", c.author, c.body AS text, c.created_at AS "createdAt"
		FROM gallery_comments c JOIN gallery_shares g ON g.id = c.share_id WHERE g.owner_id = $1`)},
	{"clientSubmissions", false, exportRow(`
		SELECT s.id, s.share_id AS "shareId", s.name, s.note, s.submitted_at AS "submittedAt",
		       s.reopened_at AS "reopenedAt"
		FROM gallery_submissions s JOIN gallery_shares g ON g.id = s.share_id
		WHERE g.owner_id = $1 ORDER BY s.submitted_at, s.id`)},
	{"clientSubmissionPhotos", false, exportRow(`
		SELECT p.submission_id AS "submissionId", p.image_id AS "imageId", p.position, p.filename
		FROM gallery_submission_photos p
		JOIN gallery_submissions s ON s.id = p.submission_id
		JOIN gallery_shares g ON g.id = s.share_id
		WHERE g.owner_id = $1 ORDER BY p.submission_id, p.position`)},
	{"clientInsights", false, exportRow(`
		SELECT gi.share_id AS "shareId", gi.image_id AS "imageId", gi.opens, gi.reopen,
		       gi.dwell_ms AS "dwellMs", gi.updated_at AS "updatedAt"
		FROM gallery_insights gi JOIN gallery_shares g ON g.id = gi.share_id WHERE g.owner_id = $1`)},
	{"photoOrderSettings", true, exportRow(`
		SELECT enabled, sizes, digital_price AS "digitalPrice", bank_bin AS "bankBin",
		       bank_account AS "bankAccount", bank_account_name AS "bankAccountName", message,
		       updated_at AS "updatedAt"
		FROM photo_order_settings WHERE user_id = $1`)},
	{"photoOrders", false, exportRow(`
		SELECT o.id, o.code, o.share_id AS "shareId", o.customer_name AS "customerName",
		       o.customer_phone AS "customerPhone", o.customer_email AS "customerEmail",
		       o.customer_note AS "customerNote", o.total, o.status, o.paid, o.paid_at AS "paidAt",
		       o.paid_amount AS "paidAmount", o.history, o.created_at AS "createdAt", o.updated_at AS "updatedAt"
		FROM photo_orders o JOIN gallery_shares g ON g.id = o.share_id
		WHERE g.owner_id = $1 ORDER BY o.created_at, o.id`)},
	{"photoOrderItems", false, exportRow(`
		SELECT i.order_id AS "orderId", i.position, i.image_id AS "imageId", i.filename, i.kind,
		       i.size_key AS "sizeKey", i.size_label AS "sizeLabel", i.width_mm AS "widthMm",
		       i.height_mm AS "heightMm", i.quantity, i.unit_price AS "unitPrice", i.line_total AS "lineTotal"
		FROM photo_order_items i
		JOIN photo_orders o ON o.id = i.order_id
		JOIN gallery_shares g ON g.id = o.share_id
		WHERE g.owner_id = $1 ORDER BY i.order_id, i.position`)},
	{"bookingSettings", true, exportRow(`
		SELECT bank_bin AS "bankBin", bank_account AS "bankAccount",
		       bank_account_name AS "bankAccountName", message, updated_at AS "updatedAt"
		FROM booking_settings WHERE user_id = $1`)},
	{"bookingAvailability", true, exportRow(`
		SELECT timezone, step_minutes AS "stepMinutes", capacity, hold_hours AS "holdHours",
		       days_ahead AS "daysAhead", slots_enabled AS "slotsEnabled", updated_at AS "updatedAt"
		FROM booking_availability WHERE user_id = $1`)},
	{"bookingWorkingHours", false, exportRow(`
		SELECT id, weekday, start_minute AS "startMinute", end_minute AS "endMinute"
		FROM booking_working_hours WHERE user_id = $1 ORDER BY weekday, start_minute, id`)},
	{"bookingBlackouts", false, exportRow(`
		SELECT id, day AS date, start_minute AS "startMinute", end_minute AS "endMinute",
		       reason, created_at AS "createdAt"
		FROM booking_blackouts WHERE user_id = $1 ORDER BY day, id`)},
	{"bookingPackages", false, exportRow(`
		SELECT id, name, description, duration_minutes AS "durationMinutes", price_vnd AS "price",
		       deposit_vnd AS "deposit", active, created_at AS "createdAt", updated_at AS "updatedAt"
		FROM booking_packages WHERE user_id = $1 ORDER BY created_at, id`)},
	{"bookingLinks", false, exportRow(`
		SELECT id, title, enabled, expires_at AS "expiresAt", revoked_at AS "revokedAt",
		       created_at AS "createdAt", updated_at AS "updatedAt"
		FROM booking_links WHERE user_id = $1 ORDER BY created_at, id`)},
	{"bookingRequests", false, exportRow(`
		SELECT id, code, link_id AS "linkId", package_name AS "packageName",
		       package_description AS "packageDescription", duration_minutes AS "durationMinutes",
		       price_vnd AS "price", deposit_vnd AS "deposit", customer_name AS "customerName",
		       customer_phone AS "customerPhone", customer_email AS "customerEmail",
		       customer_note AS "customerNote", desired_date AS "desiredDate", desired_time AS "desiredTime",
		       status, deposit_paid AS "depositPaid", deposit_paid_at AS "depositPaidAt",
		       deposit_reference AS "depositReference", history, client_id AS "clientId",
		       session_id AS "sessionId", created_at AS "createdAt", updated_at AS "updatedAt",
		       slot_start AS "slotStart", slot_end AS "slotEnd", slot_timezone AS "slotTimezone",
		       hold_expires_at AS "holdExpiresAt"
		FROM booking_requests WHERE user_id = $1 ORDER BY created_at, id`)},
	{"photoPayments", false, exportRow(`
		SELECT p.id, p.source, p.external_id AS "externalId", p.amount, p.content,
		       p.occurred_at AS "occurredAt", p.match_status AS "matchStatus",
		       p.order_id AS "orderId", o.code AS "orderCode", p.match_method AS "matchMethod",
		       p.matched_at AS "matchedAt", p.created_at AS "createdAt"
		FROM photo_payments p LEFT JOIN photo_orders o ON o.id = p.order_id
		WHERE p.owner_id = $1 ORDER BY p.occurred_at, p.id`)},
	{"clientReceipts", false, exportRow(`
		SELECT r.id, r.share_id AS "shareId", r.name, r.note, r.confirmed_at AS "confirmedAt",
		       r.reopened_at AS "reopenedAt", r.photo_count AS "photoCount", r.photos,
		       encode(r.signature_png, 'base64') AS "signaturePngBase64", r.key_id AS "keyId"
		FROM gallery_receipts r JOIN gallery_shares g ON g.id = r.share_id
		WHERE g.owner_id = $1 ORDER BY r.confirmed_at, r.id`)},
	{"auditEvents", false, exportRow(`
		SELECT created_at AS "createdAt", action, target_kind AS "targetKind",
		       target_id AS "targetId", metadata
		FROM audit_events WHERE user_id = $1 ORDER BY created_at, id`)},
	{"studioMembers", false, exportRow(`
		SELECT studio_owner_id AS "studioOwnerId", role, created_at AS "joinedAt", updated_at AS "updatedAt"
		FROM studio_members WHERE user_id = $1 ORDER BY studio_owner_id`)},
	{"studioInvites", false, exportRow(`
		SELECT id, studio_owner_id AS "studioOwnerId", role, max_uses AS "maxUses", uses,
		       expires_at AS "expiresAt", created_at AS "createdAt", revoked_at AS "revokedAt"
		FROM studio_invites WHERE studio_owner_id = $1 OR created_by = $1 ORDER BY created_at, id`)},
}

// Export đọc trong một giao dịch chỉ-đọc có ảnh chụp nhất quán: người dùng đang chụp dở thì
// file vẫn không có chỉnh sửa nào trỏ tới một ảnh vắng mặt. Mỗi lúc chỉ giữ một dòng trong
// bộ nhớ, nên tài khoản lớn không tốn RAM hơn tài khoản nhỏ.
func (r *AccountRepo) Export(ctx context.Context, userID string, w io.Writer) error {
	opts := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	return pgx.BeginTxFunc(ctx, r.pool, opts, func(tx pgx.Tx) error {
		var one int
		err := tx.QueryRow(ctx, `SELECT 1 FROM users WHERE id = $1`, userID).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
			return account.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("đọc người dùng: %w", err)
		}
		at, err := json.Marshal(r.now().UTC())
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, `{"format":"hfoto-account","version":1,"exportedAt":%s`, at); err != nil {
			return err
		}
		for _, sec := range exportSections {
			if err := exportTo(ctx, tx, w, sec, userID); err != nil {
				return fmt.Errorf("xuất mục %s: %w", sec.name, err)
			}
		}
		// Có trường này nghĩa là file không bị cắt ngang.
		_, err = io.WriteString(w, `,"complete":true}`+"\n")
		return err
	})
}

func exportTo(ctx context.Context, tx pgx.Tx, w io.Writer, sec exportSection, userID string) error {
	rows, err := tx.Query(ctx, sec.sql, userID)
	if err != nil {
		return err
	}
	defer rows.Close()

	open, end := "[", "]"
	if sec.single {
		open, end = "", ""
	}
	if _, err := fmt.Fprintf(w, "\n,%q:%s", sec.name, open); err != nil {
		return err
	}
	n := 0
	for ; rows.Next(); n++ {
		var row string
		if err := rows.Scan(&row); err != nil {
			return err
		}
		if n > 0 {
			row = "\n," + row
		}
		if _, err := io.WriteString(w, row); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if sec.single && n == 0 {
		end = "null"
	}
	_, err = io.WriteString(w, end)
	return err
}

var _ account.Exporter = (*AccountRepo)(nil)
