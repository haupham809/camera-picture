package api

import (
	"net/http"

	"github.com/hauph/camera/backend/internal/authz"
	"github.com/hauph/camera/backend/internal/protocol"
)

// renameImages đổi tên hàng loạt ảnh theo mẫu.
//
// Handler chỉ giải mã và chuyển tiếp: toàn bộ kiểm tra (mẫu, trùng tên, quyền
// với ảnh trong buổi) nằm trong store để bản Postgres và bản in-memory hành xử
// giống hệt nhau, và để kiểm tra + ghi nằm chung một giao dịch.
func (s *Server) renameImages(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorizeSession(w, r, r.PathValue("sessionID"), authz.ActionWrite); !ok {
		return
	}
	var req protocol.RenameImagesRequest
	if !decode(w, r, &req) {
		return
	}
	renamed, err := s.store.RenameImages(r.Context(), r.PathValue("sessionID"), req)
	if err != nil {
		s.failStore(w, err, "RenameImages")
		return
	}
	if renamed == nil {
		renamed = []protocol.RenamedImage{}
	}
	respond(w, http.StatusOK, protocol.RenameImagesResponse{
		Renamed: renamed,
		Count:   len(renamed),
	})
}
