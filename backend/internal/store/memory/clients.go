package memory

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/hauph/camera/backend/internal/store"
)

func (s *Store) CreateClient(_ context.Context, userID, name, phone, email, note string) (store.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	cl := &store.Client{
		ID: s.newID(), UserID: userID, Name: name, Phone: phone, Email: email, Note: note,
		CreatedAt: now, UpdatedAt: now,
	}
	s.clients[cl.ID] = cl
	return *cl, nil
}

func (s *Store) GetClient(_ context.Context, clientID string) (store.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cl, ok := s.clients[clientID]
	if !ok {
		return store.Client{}, store.ErrNotFound
	}
	return *cl, nil
}

func (s *Store) ListClients(_ context.Context, userID, query string, limit int, before *store.ClientCursor) ([]store.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	words := store.SearchWords(query)
	out := []store.Client{}
	for _, cl := range s.clients {
		if cl.UserID != userID {
			continue
		}
		if !matchesAll(store.FoldText(cl.Name+" "+cl.Phone+" "+cl.Email+" "+cl.Note), words) {
			continue
		}
		if before != nil && !newer(before.CreatedAt, before.ID, cl.CreatedAt, cl.ID) {
			continue
		}
		out = append(out, *cl)
	}
	sort.Slice(out, func(i, j int) bool {
		return newer(out[i].CreatedAt, out[i].ID, out[j].CreatedAt, out[j].ID)
	})
	if n := store.ClampClientLimit(limit); len(out) > n {
		out = out[:n]
	}
	return out, nil
}

func (s *Store) UpdateClient(_ context.Context, clientID, name, phone, email, note string) (store.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cl, ok := s.clients[clientID]
	if !ok {
		return store.Client{}, store.ErrNotFound
	}
	cl.Name, cl.Phone, cl.Email, cl.Note = name, phone, email, note
	cl.UpdatedAt = s.now()
	// Giữ tên khách hiển thị trên buổi chụp khớp với sổ khách.
	for _, sess := range s.sessions {
		if sess.ClientID == clientID {
			sess.ClientName = name
		}
	}
	return *cl, nil
}

func (s *Store) DeleteClient(_ context.Context, clientID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.clients[clientID]; !ok {
		return store.ErrNotFound
	}
	for _, sess := range s.sessions {
		if sess.ClientID == clientID {
			sess.ClientID = ""
		}
	}
	delete(s.clients, clientID)
	return nil
}

func (s *Store) ListClientSessions(_ context.Context, userID, clientID string) ([]store.SessionSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := []store.SessionSummary{}
	at := map[string]int{}
	for _, sess := range s.sessions {
		if sess.UserID != userID || sess.ClientID != clientID {
			continue
		}
		at[sess.ID] = len(out)
		out = append(out, store.SessionSummary{Session: cloneSession(*sess)})
	}
	sort.Slice(out, func(i, j int) bool {
		return newer(out[i].StartedAt, out[i].ID, out[j].StartedAt, out[j].ID)
	})
	// Chỉ số sắp lại sau khi sort.
	for i := range out {
		at[out[i].ID] = i
	}
	for _, row := range s.images {
		if i, ok := at[row.sessionID]; ok && !row.rec.Deleted {
			out[i].ShotCount++
		}
	}
	return out, nil
}

func (s *Store) CreateSessionWithClient(_ context.Context, userID, name, clientName, clientID string, startedAt time.Time) (store.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if clientID != "" {
		cl, ok := s.clients[clientID]
		if !ok || cl.UserID != userID {
			return store.Session{}, fmt.Errorf("%w: clientId không thuộc tài khoản này", store.ErrInvalidInput)
		}
		clientName = cl.Name
	}
	sess := &store.Session{
		ID:         s.newID(),
		UserID:     userID,
		Name:       name,
		ClientName: clientName,
		ClientID:   clientID,
		StartedAt:  startedAt,
	}
	s.sessions[sess.ID] = sess
	return cloneSession(*sess), nil
}

func (s *Store) UpdateSession(_ context.Context, sessionID, name, clientName string, clientID *string) (store.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, ok := s.sessions[sessionID]
	if !ok {
		return store.Session{}, store.ErrNotFound
	}
	if clientID != nil {
		if *clientID == "" {
			sess.ClientID = ""
		} else {
			cl, ok := s.clients[*clientID]
			if !ok || cl.UserID != sess.UserID {
				return store.Session{}, fmt.Errorf("%w: clientId không thuộc tài khoản này", store.ErrInvalidInput)
			}
			sess.ClientID = *clientID
			clientName = cl.Name
		}
	}
	sess.Name, sess.ClientName = name, clientName
	return cloneSession(*sess), nil
}

func (s *Store) SetSessionClient(_ context.Context, sessionID, clientID string) (store.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, ok := s.sessions[sessionID]
	if !ok {
		return store.Session{}, store.ErrNotFound
	}
	if clientID == "" {
		sess.ClientID = ""
		return cloneSession(*sess), nil
	}
	cl, ok := s.clients[clientID]
	if !ok || cl.UserID != sess.UserID {
		return store.Session{}, fmt.Errorf("%w: clientId không thuộc tài khoản này", store.ErrInvalidInput)
	}
	sess.ClientID = clientID
	sess.ClientName = cl.Name
	return cloneSession(*sess), nil
}
