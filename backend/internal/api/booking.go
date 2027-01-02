package api

import (
	"context"
	"errors"

	"github.com/hauph/camera/backend/internal/authz"
	"github.com/hauph/camera/backend/internal/booking"
)

func bookingAuthzErr(err error) error {
	switch {
	case errors.Is(err, authz.ErrNotFound):
		return booking.ErrNotFound
	case errors.Is(err, authz.ErrForbidden):
		return booking.ErrForbidden
	}
	return err
}

// SetBooking bật khu đặt lịch chụp có cọc. Quyền studio dùng chung lớp authz:
// owner/editor quản lý, viewer chỉ đọc, thành viên thiếu quyền 403, người ngoài 404.
func (s *Server) SetBooking(d booking.Deps) error {
	d.RequireAuth, d.UserID, d.Log = s.requireAuth, currentUserID, s.log
	if d.Notify == nil {
		d.Notify = s.notifier
	}
	if d.OwnerEmail == nil {
		d.OwnerEmail = s.ownerEmail
	}
	d.Resolve = func(ctx context.Context, actorID, action string) (string, error) {
		act := authz.ActionRead
		if action == booking.AccessManage {
			act = authz.ActionShareManage
		}
		ownerID, _, err := s.authz.AuthorizeActive(ctx, actorID, act)
		if err != nil {
			return "", bookingAuthzErr(err)
		}
		return ownerID, nil
	}
	h, err := booking.New(d)
	if err != nil {
		return err
	}
	s.booking = h
	return nil
}
