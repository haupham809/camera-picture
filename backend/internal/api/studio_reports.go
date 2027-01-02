package api

import (
	"context"
	"errors"

	"github.com/hauph/camera/backend/internal/authz"
	"github.com/hauph/camera/backend/internal/reports"
)

func reportsAuthzErr(err error) error {
	switch {
	case errors.Is(err, authz.ErrNotFound):
		return reports.ErrNotFound
	case errors.Is(err, authz.ErrForbidden):
		return reports.ErrForbidden
	}
	return err
}

// SetReports bật báo cáo doanh thu & kinh doanh theo studio. Quyền đi qua lớp
// authz studio với hành động tài chính: chỉ chủ studio xem được, editor/viewer
// nhận 403 forbidden, người ngoài và studio không tồn tại nhận 404 như tài
// nguyên không có.
func (s *Server) SetReports(repo reports.Repo) error {
	h, err := reports.New(reports.Deps{
		Repo: repo, RequireAuth: s.requireAuth, UserID: currentUserID, Log: s.log,
		Resolve: func(ctx context.Context, actorID, studioID, _ string) (string, error) {
			if _, err := s.authz.Authorize(ctx, actorID, studioID, authz.ActionFinanceRead); err != nil {
				return "", reportsAuthzErr(err)
			}
			return studioID, nil
		},
	})
	if err != nil {
		return err
	}
	s.reports = h
	return nil
}
