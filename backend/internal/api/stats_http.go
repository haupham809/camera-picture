package api

import (
	"net/http"

	"github.com/hauph/camera/backend/internal/authz"
	"github.com/hauph/camera/backend/internal/protocol"
)

// sessionStats trả thống kê buổi chụp. Quyền đọc đủ cho chủ, editor và viewer;
// người ngoài studio nhận 404 từ authorizeSession như tài nguyên không tồn tại.
func (s *Server) sessionStats(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("sessionID")
	if _, ok := s.authorizeSession(w, r, sessionID, authz.ActionRead); !ok {
		return
	}
	stats, err := s.store.SessionStats(r.Context(), sessionID)
	if err != nil {
		s.failStore(w, err, "SessionStats")
		return
	}
	// Mảng rỗng trong Go serialize thành null nếu là nil; client TS không được nhận
	// null ở chỗ chờ mảng. Chuẩn hoá tại đây như handler changes làm.
	if stats.ByHour == nil {
		stats.ByHour = []protocol.StatBucket{}
	}
	if stats.ByRating == nil {
		stats.ByRating = []protocol.StatBucket{}
	}
	if stats.ByLens == nil {
		stats.ByLens = []protocol.StatBucket{}
	}
	if stats.ByFocal == nil {
		stats.ByFocal = []protocol.StatBucket{}
	}
	if stats.ByISO == nil {
		stats.ByISO = []protocol.StatBucket{}
	}
	if stats.ByShutter == nil {
		stats.ByShutter = []protocol.StatBucket{}
	}
	respond(w, http.StatusOK, stats)
}
