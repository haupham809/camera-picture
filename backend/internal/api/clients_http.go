package api

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hauph/camera/backend/internal/clients"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
)

func (s *Server) clientRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/clients", s.requireAuth(s.listClients))
	mux.HandleFunc("POST /v1/clients", s.requireAuth(s.createClient))
	mux.HandleFunc("GET /v1/clients/{clientID}", s.requireAuth(s.getClient))
	mux.HandleFunc("PATCH /v1/clients/{clientID}", s.requireAuth(s.updateClient))
	// PUT như bí danh cho client dùng cách thay toàn bộ; cùng một hàm, trường vắng giữ nguyên.
	mux.HandleFunc("PUT /v1/clients/{clientID}", s.requireAuth(s.updateClient))
	mux.HandleFunc("DELETE /v1/clients/{clientID}", s.requireAuth(s.deleteClient))
	mux.HandleFunc("GET /v1/clients/{clientID}/sessions", s.requireAuth(s.listClientSessions))
	mux.HandleFunc("PUT /v1/clients/{clientID}/sessions/{sessionID}", s.requireAuth(s.attachClientSession))
	mux.HandleFunc("DELETE /v1/clients/{clientID}/sessions/{sessionID}", s.requireAuth(s.detachClientSession))
}

type clientRequest struct {
	Name  string `json:"name"`
	Phone string `json:"phone"`
	Email string `json:"email"`
	Note  string `json:"note"`
}

type updateClientRequest struct {
	Name  *string `json:"name"`
	Phone *string `json:"phone"`
	Email *string `json:"email"`
	Note  *string `json:"note"`
}

type listClientsResponse struct {
	Clients    []store.Client `json:"clients"`
	NextBefore string         `json:"nextBefore"`
}

// ownsClient kiểm tra khách thuộc người đang gọi. Không tồn tại và của người khác
// trả cùng một 404, cùng lý do với ownsSession.
func (s *Server) ownsClient(w http.ResponseWriter, r *http.Request, clientID string) (store.Client, bool) {
	user, ok := userFrom(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return store.Client{}, false
	}
	cl, err := s.store.GetClient(r.Context(), clientID)
	if err != nil || cl.UserID != user.ID {
		fail(w, http.StatusNotFound, protocol.ErrCodeNotFound, "không tìm thấy")
		return store.Client{}, false
	}
	return cl, true
}

func (s *Server) createClient(w http.ResponseWriter, r *http.Request) {
	var req clientRequest
	if !decode(w, r, &req) {
		return
	}
	in, err := clients.Normalize(req.Name, req.Phone, req.Email, req.Note)
	if err != nil {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
		return
	}
	user, ok := userFrom(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return
	}
	cl, err := s.store.CreateClient(r.Context(), user.ID, in.Name, in.Phone, in.Email, in.Note)
	if err != nil {
		s.failStore(w, err, "CreateClient")
		return
	}
	respond(w, http.StatusCreated, cl)
}

func (s *Server) listClients(w http.ResponseWriter, r *http.Request) {
	user, ok := userFrom(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return
	}
	limit, err := parseInt64(r.URL.Query().Get("limit"), 0)
	if err != nil || limit < 0 {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "limit phải là số nguyên không âm")
		return
	}
	before, err := decodeClientCursor(r.URL.Query().Get("before"))
	if err != nil {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "con trỏ phân trang không hợp lệ")
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(query) > maxSearchBytes || !utf8.ValidString(query) || strings.Contains(query, "\x00") {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "từ khoá tìm kiếm không hợp lệ")
		return
	}
	n := store.ClampClientLimit(int(min(limit, store.MaxClientLimit)))
	list, err := s.store.ListClients(r.Context(), user.ID, query, n, before)
	if err != nil {
		s.failStore(w, err, "ListClients")
		return
	}
	if list == nil {
		list = []store.Client{}
	}
	resp := listClientsResponse{Clients: list}
	if len(list) == n {
		resp.NextBefore = encodeClientCursor(list[len(list)-1])
	}
	respond(w, http.StatusOK, resp)
}

func encodeClientCursor(c store.Client) string {
	return base64.RawURLEncoding.EncodeToString(
		[]byte(c.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + c.ID))
}

func decodeClientCursor(raw string) (*store.ClientCursor, error) {
	if raw == "" {
		return nil, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, store.ErrInvalidCursor
	}
	at, id, ok := strings.Cut(string(b), "|")
	if !ok || id == "" || strings.Contains(id, "\x00") {
		return nil, store.ErrInvalidCursor
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return nil, store.ErrInvalidCursor
	}
	return &store.ClientCursor{CreatedAt: t, ID: id}, nil
}

func (s *Server) getClient(w http.ResponseWriter, r *http.Request) {
	cl, ok := s.ownsClient(w, r, r.PathValue("clientID"))
	if !ok {
		return
	}
	respond(w, http.StatusOK, cl)
}

func (s *Server) updateClient(w http.ResponseWriter, r *http.Request) {
	cur, ok := s.ownsClient(w, r, r.PathValue("clientID"))
	if !ok {
		return
	}
	var req updateClientRequest
	if !decode(w, r, &req) {
		return
	}
	// PATCH: trường vắng giữ nguyên, gửi chuỗi rỗng để xoá. Form app gửi đủ cả bốn.
	name, phone, email, note := cur.Name, cur.Phone, cur.Email, cur.Note
	if req.Name != nil {
		name = *req.Name
	}
	if req.Phone != nil {
		phone = *req.Phone
	}
	if req.Email != nil {
		email = *req.Email
	}
	if req.Note != nil {
		note = *req.Note
	}
	in, err := clients.Normalize(name, phone, email, note)
	if err != nil {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
		return
	}
	cl, err := s.store.UpdateClient(r.Context(), r.PathValue("clientID"), in.Name, in.Phone, in.Email, in.Note)
	if err != nil {
		s.failStore(w, err, "UpdateClient")
		return
	}
	respond(w, http.StatusOK, cl)
}

func (s *Server) deleteClient(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.ownsClient(w, r, r.PathValue("clientID")); !ok {
		return
	}
	if err := s.store.DeleteClient(r.Context(), r.PathValue("clientID")); err != nil {
		s.failStore(w, err, "DeleteClient")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listClientSessions(w http.ResponseWriter, r *http.Request) {
	cl, ok := s.ownsClient(w, r, r.PathValue("clientID"))
	if !ok {
		return
	}
	user, _ := userFrom(r.Context())
	list, err := s.store.ListClientSessions(r.Context(), user.ID, cl.ID)
	if err != nil {
		s.failStore(w, err, "ListClientSessions")
		return
	}
	if list == nil {
		list = []store.SessionSummary{}
	}
	respond(w, http.StatusOK, listSessionsResponse{Sessions: list})
}

func (s *Server) attachClientSession(w http.ResponseWriter, r *http.Request) {
	cl, ok := s.ownsClient(w, r, r.PathValue("clientID"))
	if !ok {
		return
	}
	sessionID := r.PathValue("sessionID")
	if !s.ownsSession(w, r, sessionID) {
		return
	}
	sess, err := s.store.SetSessionClient(r.Context(), sessionID, cl.ID)
	if err != nil {
		s.failStore(w, err, "SetSessionClient")
		return
	}
	respond(w, http.StatusOK, sess)
}

func (s *Server) detachClientSession(w http.ResponseWriter, r *http.Request) {
	cl, ok := s.ownsClient(w, r, r.PathValue("clientID"))
	if !ok {
		return
	}
	sessionID := r.PathValue("sessionID")
	if !s.ownsSession(w, r, sessionID) {
		return
	}
	sess, err := s.store.GetSession(r.Context(), sessionID)
	if err != nil {
		s.failStore(w, err, "GetSession")
		return
	}
	if sess.ClientID == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if sess.ClientID != cl.ID {
		fail(w, http.StatusNotFound, protocol.ErrCodeNotFound, "không tìm thấy")
		return
	}
	if _, err := s.store.SetSessionClient(r.Context(), sessionID, ""); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			fail(w, http.StatusNotFound, protocol.ErrCodeNotFound, "không tìm thấy")
			return
		}
		s.failStore(w, err, "SetSessionClient")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
