package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hauph/camera/backend/internal/authz"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
)

const (
	studioInviteDefaultDays = 7
	studioInviteMaxDays     = 30
	studioInviteMaxActive   = 20

	studioAcceptWindow       = 15 * time.Minute
	studioAcceptMaxPerClient = 20
	studioAcceptMaxPerToken  = 30
)

// studioLimiter là bộ đếm lượt theo cửa sổ cố định trong bộ nhớ, đủ để chặn dò
// token lời mời hàng loạt mà không cần thêm bảng.
type studioLimiter struct {
	mu   sync.Mutex
	hits map[string]studioHit
}

type studioHit struct {
	start time.Time
	count int
}

func (l *studioLimiter) take(key string, now time.Time) (ok bool, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hits == nil {
		l.hits = map[string]studioHit{}
	}
	h := l.hits[key]
	if h.start.IsZero() || !now.Before(h.start.Add(studioAcceptWindow)) {
		h = studioHit{start: now}
	}
	h.count++
	l.hits[key] = h
	if len(l.hits) > 1024 {
		for k, v := range l.hits {
			if !now.Before(v.start.Add(2 * studioAcceptWindow)) {
				delete(l.hits, k)
			}
		}
	}
	max := studioAcceptMaxPerClient
	if strings.HasPrefix(key, "token:") {
		max = studioAcceptMaxPerToken
	}
	if h.count > max {
		return false, h.start.Add(studioAcceptWindow).Sub(now)
	}
	return true, 0
}

// reset xoá bộ đếm của một key; dùng trong test để không phải chờ cửa sổ.
func (l *studioLimiter) reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.hits = map[string]studioHit{}
}

func newStudioInviteToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func validStudioInviteToken(t string) bool {
	if len(t) != 43 {
		return false
	}
	_, err := base64.RawURLEncoding.Strict().DecodeString(t)
	return err == nil
}

func hashStudioInviteToken(t string) []byte {
	sum := sha256.Sum256([]byte(t))
	return sum[:]
}

// SetPublicBaseURL đặt địa chỉ công khai để dựng link mời đầy đủ. Rỗng thì trả
// đường dẫn tương đối.
func (s *Server) SetPublicBaseURL(u string) { s.publicBase = strings.TrimRight(u, "/") }

func (s *Server) studioRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/studio", s.requireAuth(s.studioInfo))
	mux.HandleFunc("GET /v1/studio/members", s.requireAuth(s.listStudioMembers))
	mux.HandleFunc("PATCH /v1/studio/members/{userID}", s.requireAuth(s.changeStudioMemberRole))
	mux.HandleFunc("DELETE /v1/studio/members/{userID}", s.requireAuth(s.removeStudioMember))
	mux.HandleFunc("POST /v1/studio/transfer-owner", s.requireAuth(s.transferStudioOwnership))
	mux.HandleFunc("GET /v1/studio/invites", s.requireAuth(s.listStudioInvites))
	mux.HandleFunc("POST /v1/studio/invites", s.requireAuth(s.createStudioInvite))
	mux.HandleFunc("DELETE /v1/studio/invites/{inviteID}", s.requireAuth(s.revokeStudioInvite))
	mux.HandleFunc("POST /v1/studio/invites/accept", s.requireAuth(s.acceptStudioInvite))
}

type studioMemberPayload struct {
	UserID   string     `json:"userId"`
	Role     string     `json:"role"`
	JoinedAt *time.Time `json:"joinedAt,omitempty"`
	Name     string     `json:"name,omitempty"`
	Email    string     `json:"email,omitempty"`
}

type studioInvitePayload struct {
	ID        string     `json:"id"`
	Role      string     `json:"role"`
	CreatedAt time.Time  `json:"createdAt"`
	ExpiresAt time.Time  `json:"expiresAt"`
	RevokedAt *time.Time `json:"revokedAt,omitempty"`
	MaxUses   int        `json:"maxUses"`
	Uses      int        `json:"uses"`
	Active    bool       `json:"active"`
}

type studioInfoPayload struct {
	StudioOwnerID string                `json:"studioOwnerId"`
	Role          string                `json:"role"`
	Members       []studioMemberPayload `json:"members"`
	Invites       []studioInvitePayload `json:"invites,omitempty"`
}

func (s *Server) studioMembers(ctx context.Context, studioOwnerID string) ([]store.StudioMember, error) {
	members, err := s.store.ListStudioMembers(ctx, studioOwnerID)
	if err != nil {
		return nil, err
	}
	hasAnchor := false
	for _, m := range members {
		if m.UserID == studioOwnerID {
			hasAnchor = true
			break
		}
	}
	if !hasAnchor {
		members = append(members, store.StudioMember{
			StudioOwnerID: studioOwnerID, UserID: studioOwnerID, Role: store.StudioRoleOwner,
		})
	}
	sort.SliceStable(members, func(i, j int) bool {
		if (members[i].UserID == studioOwnerID) != (members[j].UserID == studioOwnerID) {
			return members[i].UserID == studioOwnerID
		}
		if !members[i].CreatedAt.Equal(members[j].CreatedAt) {
			return members[i].CreatedAt.Before(members[j].CreatedAt)
		}
		return members[i].UserID < members[j].UserID
	})
	return members, nil
}

func (s *Server) toStudioMemberPayloads(ctx context.Context, members []store.StudioMember) []studioMemberPayload {
	out := make([]studioMemberPayload, 0, len(members))
	for _, m := range members {
		p := studioMemberPayload{UserID: m.UserID, Role: string(m.Role)}
		if !m.CreatedAt.IsZero() {
			t := m.CreatedAt
			p.JoinedAt = &t
		}
		if s.auth != nil {
			if u, err := s.auth.UserByID(ctx, m.UserID); err == nil {
				p.Name, p.Email = u.Name, u.Email
			}
		}
		out = append(out, p)
	}
	return out
}

func (s *Server) studioInfo(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(w, r)
	if !ok {
		return
	}
	ownerID, role, err := s.authz.AuthorizeActive(r.Context(), actor, authz.ActionRead)
	if err != nil {
		s.failAuthz(w, err, "AuthorizeActive")
		return
	}
	members, err := s.studioMembers(r.Context(), ownerID)
	if err != nil {
		s.failStore(w, err, "ListStudioMembers")
		return
	}
	out := studioInfoPayload{
		StudioOwnerID: ownerID, Role: string(role),
		Members: s.toStudioMemberPayloads(r.Context(), members),
	}
	if authz.Allowed(role, authz.ActionStudioManage) {
		inv, err := s.store.ListStudioInvites(r.Context(), ownerID)
		if err != nil {
			s.failStore(w, err, "ListStudioInvites")
			return
		}
		out.Invites = toStudioInvitePayloads(inv, time.Now())
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, http.StatusOK, out)
}

func (s *Server) listStudioMembers(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(w, r)
	if !ok {
		return
	}
	ownerID, _, err := s.authz.AuthorizeActive(r.Context(), actor, authz.ActionRead)
	if err != nil {
		s.failAuthz(w, err, "AuthorizeActive")
		return
	}
	members, err := s.studioMembers(r.Context(), ownerID)
	if err != nil {
		s.failStore(w, err, "ListStudioMembers")
		return
	}
	respond(w, http.StatusOK, map[string]any{
		"studioOwnerId": ownerID,
		"members":       s.toStudioMemberPayloads(r.Context(), members),
	})
}

func toStudioInvitePayloads(list []store.StudioInvite, now time.Time) []studioInvitePayload {
	out := make([]studioInvitePayload, 0, len(list))
	for _, inv := range list {
		out = append(out, studioInvitePayload{
			ID: inv.ID, Role: string(inv.Role), CreatedAt: inv.CreatedAt, ExpiresAt: inv.ExpiresAt,
			RevokedAt: inv.RevokedAt, MaxUses: inv.MaxUses, Uses: inv.Uses, Active: inv.Active(now),
		})
	}
	return out
}

func (s *Server) changeStudioMemberRole(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(w, r)
	if !ok {
		return
	}
	ownerID, _, err := s.authz.AuthorizeActive(r.Context(), actor, authz.ActionStudioManage)
	if err != nil {
		s.failAuthz(w, err, "AuthorizeActive")
		return
	}
	var req struct {
		Role string `json:"role"`
	}
	if !decode(w, r, &req) {
		return
	}
	targetID := r.PathValue("userID")
	if err := s.store.SetStudioMemberRole(r.Context(), ownerID, actor, targetID,
		store.StudioRole(req.Role), time.Now().UTC()); err != nil {
		s.failStore(w, err, "SetStudioMemberRole")
		return
	}
	respond(w, http.StatusOK, map[string]any{"userId": targetID, "role": req.Role})
}

func (s *Server) removeStudioMember(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(w, r)
	if !ok {
		return
	}
	ownerID, _, err := s.authz.AuthorizeActive(r.Context(), actor, authz.ActionStudioManage)
	if err != nil {
		s.failAuthz(w, err, "AuthorizeActive")
		return
	}
	targetID := r.PathValue("userID")
	if err := s.store.RemoveStudioMember(r.Context(), ownerID, actor, targetID); err != nil {
		s.failStore(w, err, "RemoveStudioMember")
		return
	}
	// Cắt kênh đang mở của người vừa bị gỡ ngay, không đợi lượt kiểm quyền định kỳ.
	if s.events != nil {
		s.events.RevokeMember(ownerID, targetID)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) transferStudioOwnership(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(w, r)
	if !ok {
		return
	}
	ownerID, _, err := s.authz.AuthorizeActive(r.Context(), actor, authz.ActionStudioManage)
	if err != nil {
		s.failAuthz(w, err, "AuthorizeActive")
		return
	}
	var req struct {
		UserID string `json:"userId"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.UserID == "" {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "userId không được rỗng")
		return
	}
	if err := s.store.TransferStudioOwnership(r.Context(), ownerID, actor, req.UserID, time.Now().UTC()); err != nil {
		s.failStore(w, err, "TransferStudioOwnership")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type createStudioInviteRequest struct {
	Role          string `json:"role"`
	ExpiresInDays *int   `json:"expiresInDays"`
	MaxUses       *int   `json:"maxUses"`
}

type createStudioInviteResponse struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Token     string    `json:"token"`
	Role      string    `json:"role"`
	ExpiresAt time.Time `json:"expiresAt"`
	MaxUses   int       `json:"maxUses"`
}

func (s *Server) createStudioInvite(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(w, r)
	if !ok {
		return
	}
	ownerID, _, err := s.authz.AuthorizeActive(r.Context(), actor, authz.ActionStudioManage)
	if err != nil {
		s.failAuthz(w, err, "AuthorizeActive")
		return
	}
	var req createStudioInviteRequest
	if !decode(w, r, &req) {
		return
	}
	role := store.StudioRole(req.Role)
	if role != store.StudioRoleEditor && role != store.StudioRoleViewer {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput,
			`role phải là "editor" hoặc "viewer"`)
		return
	}
	days := studioInviteDefaultDays
	if req.ExpiresInDays != nil {
		days = *req.ExpiresInDays
	}
	if days < 1 || days > studioInviteMaxDays {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput,
			"expiresInDays phải trong khoảng 1.."+strconv.Itoa(studioInviteMaxDays))
		return
	}
	maxUses := 1
	if req.MaxUses != nil {
		maxUses = *req.MaxUses
	}
	if maxUses < 1 || maxUses > store.MaxStudioInviteUses {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput,
			"maxUses phải trong khoảng 1.."+strconv.Itoa(store.MaxStudioInviteUses))
		return
	}
	token, err := newStudioInviteToken()
	if err != nil {
		s.log.Error("sinh mã lời mời", "err", err)
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
		return
	}
	now := time.Now().UTC()
	inv := store.StudioInvite{
		ID: ids.New(), StudioOwnerID: ownerID, Role: role,
		TokenHash: hashStudioInviteToken(token), CreatedBy: actor,
		MaxUses: maxUses, ExpiresAt: now.Add(time.Duration(days) * 24 * time.Hour), CreatedAt: now,
	}
	if err := s.store.CreateStudioInvite(r.Context(), inv, studioInviteMaxActive); err != nil {
		s.failStore(w, err, "CreateStudioInvite")
		return
	}
	url := "/studio/invite/" + token
	if s.publicBase != "" {
		url = s.publicBase + url
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, http.StatusCreated, createStudioInviteResponse{
		ID: inv.ID, URL: url, Token: token, Role: string(inv.Role),
		ExpiresAt: inv.ExpiresAt, MaxUses: inv.MaxUses,
	})
}

func (s *Server) listStudioInvites(w http.ResponseWriter, r *http.Request) {
	ownerID, ok := s.authorizeActive(w, r, authz.ActionStudioManage)
	if !ok {
		return
	}
	list, err := s.store.ListStudioInvites(r.Context(), ownerID)
	if err != nil {
		s.failStore(w, err, "ListStudioInvites")
		return
	}
	respond(w, http.StatusOK, map[string]any{"invites": toStudioInvitePayloads(list, time.Now())})
}

func (s *Server) revokeStudioInvite(w http.ResponseWriter, r *http.Request) {
	ownerID, ok := s.authorizeActive(w, r, authz.ActionStudioManage)
	if !ok {
		return
	}
	if err := s.store.RevokeStudioInvite(r.Context(), ownerID, r.PathValue("inviteID"), time.Now().UTC()); err != nil {
		s.failStore(w, err, "RevokeStudioInvite")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) acceptStudioInvite(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(w, r)
	if !ok {
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if !decode(w, r, &req) {
		return
	}
	now := time.Now()
	clientKey := "client:" + hashKey(s.clientIP(r))
	if ok, wait := s.studioLimit.take(clientKey, now); !ok {
		rateLimitStudio(w, wait)
		return
	}
	tokenKey := "token:" + hex.EncodeToString(hashStudioInviteToken(req.Token))
	if ok, wait := s.studioLimit.take(tokenKey, now); !ok {
		rateLimitStudio(w, wait)
		return
	}
	if !validStudioInviteToken(req.Token) {
		s.failStore(w, store.ErrNotFound, "AcceptStudioInvite")
		return
	}
	m, err := s.store.AcceptStudioInvite(r.Context(), hashStudioInviteToken(req.Token), actor, now.UTC())
	if err != nil {
		s.failStore(w, err, "AcceptStudioInvite")
		return
	}
	respond(w, http.StatusOK, map[string]any{
		"studioOwnerId": m.StudioOwnerID,
		"role":          string(m.Role),
	})
}

func rateLimitStudio(w http.ResponseWriter, wait time.Duration) {
	secs := max(1, int((wait+time.Second-1)/time.Second))
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	fail(w, http.StatusTooManyRequests, protocol.ErrCodeRateLimited,
		"bạn thử quá nhiều lần, hãy đợi ít phút rồi thử lại")
}

func hashKey(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:8])
}
