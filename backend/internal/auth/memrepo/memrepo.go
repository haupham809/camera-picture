// Package memrepo là bản Repo lưu trong bộ nhớ cho tầng xác thực.
//
// Dùng cho test và chạy thử local. KHÔNG dùng cho production: không bền, không
// chịu được nhiều tiến trình. Nó tồn tại để các quyết định bảo mật trong
// auth.Service — quy tắc ghép tài khoản, vòng đời phiên — được test kỹ mà không
// cần dựng Postgres.
package memrepo

import (
	"bytes"
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/hauph/camera/backend/internal/account"
	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/ids"
)

type Repo struct {
	mu sync.Mutex
	n  int

	users      map[string]auth.User
	byEmail    map[string]string
	identities map[string]auth.IdentityRecord // khoá: provider\x00subject
	passwords  map[string][]byte
	sessions   map[string]auth.SessionRecord // khoá: hex của token hash
	clients    map[string]time.Time
	now        func() time.Time

	// TOTP chỉ dùng cho test. Bí mật giữ dạng thô TRONG RAM: bản postgres là nơi
	// mã hoá at-rest thật; bản này không được dùng cho production.
	totp       map[string]*totpEntry
	challenges map[string]*challengeEntry
	backupSeq  int64

	emailCodes map[string]*emailCodeEntry // khoá: userID\x00mục đích
}

type emailCodeEntry struct {
	auth.EmailCode
	attempts int
}

type totpEntry struct {
	secret       string
	confirmed    bool
	lastUsedStep int64
	backupCodes  []backupEntry
}

type backupEntry struct {
	id   int64
	salt []byte
	hash []byte
	used bool
}

type challengeEntry struct {
	userID    string
	expiresAt time.Time
	attempts  int
	consumed  bool
	createdAt time.Time
}

func New(now func() time.Time) *Repo {
	if now == nil {
		now = time.Now
	}
	return &Repo{
		users:      map[string]auth.User{},
		byEmail:    map[string]string{},
		identities: map[string]auth.IdentityRecord{},
		passwords:  map[string][]byte{},
		sessions:   map[string]auth.SessionRecord{},
		clients:    map[string]time.Time{},
		now:        now,
		totp:       map[string]*totpEntry{},
		challenges: map[string]*challengeEntry{},
		emailCodes: map[string]*emailCodeEntry{},
	}
}

func identityKey(p auth.Provider, subject string) string {
	return string(p) + "\x00" + subject
}

func sessionKey(hash []byte) string {
	return fmt.Sprintf("%x", hash)
}

func (r *Repo) UserByIdentity(_ context.Context, p auth.Provider, subject string) (auth.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec, ok := r.identities[identityKey(p, subject)]
	if !ok {
		return auth.User{}, auth.ErrUserNotFound
	}
	u, ok := r.users[rec.UserID]
	if !ok {
		return auth.User{}, auth.ErrUserNotFound
	}
	return u, nil
}

func (r *Repo) UserByEmail(_ context.Context, email string) (auth.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	id, ok := r.byEmail[email]
	if !ok {
		return auth.User{}, auth.ErrUserNotFound
	}
	return r.users[id], nil
}

func (r *Repo) UserByID(_ context.Context, id string) (auth.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	u, ok := r.users[id]
	if !ok {
		return auth.User{}, auth.ErrUserNotFound
	}
	return u, nil
}

func (r *Repo) CreateUser(_ context.Context, email, name string, emailVerified bool) (auth.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.n++
	// UUID như bản Postgres để các tầng kiểm định dạng id (album, lưu trữ) hành xử
	// giống production khi chạy test trong bộ nhớ.
	u := auth.User{
		ID:            ids.New(),
		Email:         email,
		EmailVerified: emailVerified,
		Name:          name,
		CreatedAt:     r.now(),
	}
	r.users[u.ID] = u
	// Email rỗng là hợp lệ: người dùng Apple có thể ẩn email hoàn toàn.
	if email != "" {
		r.byEmail[email] = u.ID
	}
	return u, nil
}

func (r *Repo) LinkIdentity(_ context.Context, rec auth.IdentityRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec.CreatedAt = r.now()
	if old, ok := r.identities[identityKey(rec.Provider, rec.Subject)]; ok {
		if old.UserID != rec.UserID {
			return auth.ErrIdentityTaken
		}
		rec.CreatedAt = old.CreatedAt
	}
	r.identities[identityKey(rec.Provider, rec.Subject)] = rec
	return nil
}

func (r *Repo) IdentitiesOf(_ context.Context, userID string) ([]auth.IdentityRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	var out []auth.IdentityRecord
	for _, rec := range r.identities {
		if rec.UserID == userID {
			out = append(out, rec)
		}
	}
	return out, nil
}

func (r *Repo) SetPasswordHash(_ context.Context, userID string, hash []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.passwords[userID] = hash
	return nil
}

func (r *Repo) PasswordHash(_ context.Context, userID string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	h, ok := r.passwords[userID]
	if !ok {
		return nil, auth.ErrUserNotFound
	}
	return h, nil
}

func (r *Repo) CreateSession(_ context.Context, userID string, tokenHash []byte, expiresAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.sessions[sessionKey(tokenHash)] = auth.SessionRecord{UserID: userID, ExpiresAt: expiresAt}
	return nil
}

func (r *Repo) SessionByTokenHash(_ context.Context, tokenHash []byte) (auth.SessionRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec, ok := r.sessions[sessionKey(tokenHash)]
	if !ok {
		return auth.SessionRecord{}, auth.ErrSessionInvalid
	}
	return rec, nil
}

func (r *Repo) DeleteSession(_ context.Context, tokenHash []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	delete(r.sessions, sessionKey(tokenHash))
	return nil
}

func (r *Repo) DeleteSessionsOfUser(_ context.Context, userID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	for k, rec := range r.sessions {
		if rec.UserID == userID {
			delete(r.sessions, k)
		}
	}
	return nil
}

// DeleteUser là phần của tầng xác thực khi xoá tài khoản.
func (r *Repo) DeleteUser(_ context.Context, userID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	u, ok := r.users[userID]
	if !ok {
		return account.ErrNotFound
	}
	delete(r.users, userID)
	if u.Email != "" {
		delete(r.byEmail, u.Email)
	}
	delete(r.passwords, userID)
	delete(r.totp, userID)
	delete(r.emailCodes, emailCodeKey(userID, auth.PurposeReset))
	delete(r.emailCodes, emailCodeKey(userID, auth.PurposeVerify))
	for k, rec := range r.identities {
		if rec.UserID == userID {
			delete(r.identities, k)
		}
	}
	for k, rec := range r.sessions {
		if rec.UserID == userID {
			delete(r.sessions, k)
		}
	}
	for k, ch := range r.challenges {
		if ch.userID == userID {
			delete(r.challenges, k)
		}
	}
	return nil
}

func (r *Repo) RememberClient(_ context.Context, key []byte, at time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.clients[string(key)] = at
	return nil
}

func (r *Repo) ClientKnown(_ context.Context, key []byte, since time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	at, ok := r.clients[string(key)]
	return ok && at.After(since), nil
}

// --- TOTP ---

func (r *Repo) TOTPConfigured() bool { return true }

func (r *Repo) TOTP(_ context.Context, userID string) (auth.TOTPRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	e, ok := r.totp[userID]
	if !ok {
		return auth.TOTPRecord{}, auth.ErrTOTPNotFound
	}
	rec := auth.TOTPRecord{Secret: e.secret, Confirmed: e.confirmed, LastUsedStep: e.lastUsedStep}
	if e.confirmed {
		for _, c := range e.backupCodes {
			if !c.used {
				rec.BackupCodesRemaining++
			}
		}
	}
	return rec, nil
}

func (r *Repo) SavePendingTOTP(_ context.Context, userID, secret string, _ time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if e, ok := r.totp[userID]; ok {
		if e.confirmed {
			return auth.ErrTOTPEnabled
		}
		// Thay bí mật chờ cũ, giữ đúng ngữ nghĩa của ON CONFLICT ... DO UPDATE.
		e.secret = secret
		e.lastUsedStep = 0
		return nil
	}
	r.totp[userID] = &totpEntry{secret: secret}
	return nil
}

func (r *Repo) ConfirmTOTP(_ context.Context, userID string, step int64, _ time.Time, codes []auth.BackupCodeHash) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	e, ok := r.totp[userID]
	if !ok {
		return auth.ErrTOTPNotFound
	}
	if e.confirmed || e.lastUsedStep >= step {
		return auth.ErrTOTPReplay
	}
	e.confirmed = true
	e.lastUsedStep = step
	e.backupCodes = nil
	for _, c := range codes {
		r.backupSeq++
		e.backupCodes = append(e.backupCodes, backupEntry{
			id: r.backupSeq, salt: append([]byte(nil), c.Salt...), hash: append([]byte(nil), c.Hash...),
		})
	}
	return nil
}

func (r *Repo) AdvanceTOTPStep(_ context.Context, userID string, step int64, _ time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	e, ok := r.totp[userID]
	if !ok || !e.confirmed || e.lastUsedStep >= step {
		return false, nil
	}
	e.lastUsedStep = step
	return true, nil
}

func (r *Repo) ReplaceBackupCodes(_ context.Context, userID string, codes []auth.BackupCodeHash, _ time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	e, ok := r.totp[userID]
	if !ok {
		return auth.ErrTOTPNotFound
	}
	e.backupCodes = nil
	for _, c := range codes {
		r.backupSeq++
		e.backupCodes = append(e.backupCodes, backupEntry{
			id: r.backupSeq, salt: append([]byte(nil), c.Salt...), hash: append([]byte(nil), c.Hash...),
		})
	}
	return nil
}

func (r *Repo) BackupCodes(_ context.Context, userID string) ([]auth.BackupCode, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	e, ok := r.totp[userID]
	if !ok {
		return nil, auth.ErrTOTPNotFound
	}
	var out []auth.BackupCode
	for _, c := range e.backupCodes {
		if !c.used {
			out = append(out, auth.BackupCode{ID: c.id, Salt: c.salt, Hash: c.hash})
		}
	}
	return out, nil
}

func (r *Repo) ConsumeBackupCode(_ context.Context, userID string, id int64, _ time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	e, ok := r.totp[userID]
	if !ok {
		return false, nil
	}
	for i := range e.backupCodes {
		c := &e.backupCodes[i]
		if c.id == id && !c.used {
			c.used = true
			return true, nil
		}
	}
	return false, nil
}

func (r *Repo) DeleteTOTP(_ context.Context, userID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	delete(r.totp, userID)
	for k, ch := range r.challenges {
		if ch.userID == userID {
			delete(r.challenges, k)
		}
	}
	return nil
}

func (r *Repo) CreateSignInChallenge(_ context.Context, userID string, ticketHash []byte, expiresAt, createdAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	// Phiếu cũ của cùng người không dùng lại được: mỗi lần đăng nhập một phiếu.
	for k, ch := range r.challenges {
		if ch.userID == userID && (ch.consumed || !createdAt.Before(ch.expiresAt)) {
			delete(r.challenges, k)
		}
	}
	r.challenges[string(ticketHash)] = &challengeEntry{
		userID: userID, expiresAt: expiresAt, createdAt: createdAt,
	}
	return nil
}

func (r *Repo) SignInChallenge(_ context.Context, ticketHash []byte) (auth.SignInChallenge, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	ch, ok := r.challenges[string(ticketHash)]
	if !ok {
		return auth.SignInChallenge{}, auth.ErrChallengeInvalid
	}
	return auth.SignInChallenge{
		UserID: ch.userID, ExpiresAt: ch.expiresAt, Attempts: ch.attempts, CreatedAt: ch.createdAt,
	}, nil
}

func (r *Repo) ClaimSignInChallenge(_ context.Context, ticketHash []byte, now time.Time) (auth.SignInChallenge, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	ch, ok := r.challenges[string(ticketHash)]
	if !ok || ch.consumed || !now.Before(ch.expiresAt) || ch.attempts >= auth.MaxChallengeAttempts {
		return auth.SignInChallenge{}, auth.ErrChallengeInvalid
	}
	ch.attempts++
	return auth.SignInChallenge{
		UserID: ch.userID, ExpiresAt: ch.expiresAt, Attempts: ch.attempts, CreatedAt: ch.createdAt,
	}, nil
}

func (r *Repo) ConsumeSignInChallenge(_ context.Context, ticketHash []byte, _ time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	ch, ok := r.challenges[string(ticketHash)]
	if !ok || ch.consumed {
		return false, nil
	}
	ch.consumed = true
	return true, nil
}

// --- mã gửi qua email ---

func emailCodeKey(userID string, p auth.CodePurpose) string { return userID + "\x00" + string(p) }

func (r *Repo) SaveEmailCode(_ context.Context, code auth.EmailCode) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.emailCodes[emailCodeKey(code.UserID, code.Purpose)] = &emailCodeEntry{EmailCode: code}
	return nil
}

func (r *Repo) ClaimEmailCode(_ context.Context, purpose auth.CodePurpose, email string, now time.Time) (auth.EmailCode, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	id, ok := r.byEmail[email]
	if !ok {
		return auth.EmailCode{}, auth.ErrEmailCodeInvalid
	}
	e, ok := r.emailCodes[emailCodeKey(id, purpose)]
	if !ok || e.Email != email || !now.Before(e.ExpiresAt) || e.attempts >= auth.MaxEmailCodeAttempts {
		return auth.EmailCode{}, auth.ErrEmailCodeInvalid
	}
	e.attempts++
	return e.EmailCode, nil
}

// takeEmailCode xoá mã nếu nó vẫn là mã đang chờ. Người gọi giữ mu.
func (r *Repo) takeEmailCode(code auth.EmailCode, at time.Time) bool {
	key := emailCodeKey(code.UserID, code.Purpose)
	e, ok := r.emailCodes[key]
	if !ok || !bytes.Equal(e.Hash, code.Hash) || !at.Before(e.ExpiresAt) || r.users[code.UserID].Email != e.Email {
		return false
	}
	delete(r.emailCodes, key)
	return true
}

func (r *Repo) revokeSignIns(userID string, keep []byte) {
	for k, rec := range r.sessions {
		if rec.UserID == userID && k != sessionKey(keep) {
			delete(r.sessions, k)
		}
	}
	for k, ch := range r.challenges {
		if ch.userID == userID {
			delete(r.challenges, k)
		}
	}
	delete(r.emailCodes, emailCodeKey(userID, auth.PurposeReset))
}

func (r *Repo) ResetPassword(_ context.Context, code auth.EmailCode, newHash []byte, at time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.takeEmailCode(code, at) {
		return false, nil
	}
	r.passwords[code.UserID] = newHash
	key := identityKey(auth.ProviderPassword, code.Email)
	if _, taken := r.identities[key]; !taken {
		r.identities[key] = auth.IdentityRecord{
			UserID: code.UserID, Provider: auth.ProviderPassword, Subject: code.Email, Email: code.Email,
		}
	}
	u := r.users[code.UserID]
	if e, ok := r.totp[code.UserID]; !u.EmailVerified && !(ok && e.confirmed) {
		u.EmailVerified = true
		r.users[u.ID] = u
		for k, rec := range r.identities {
			if rec.UserID == u.ID && rec.Provider != auth.ProviderPassword {
				delete(r.identities, k)
			}
		}
	}
	r.revokeSignIns(code.UserID, nil)
	delete(r.emailCodes, emailCodeKey(code.UserID, auth.PurposeVerify))
	return true, nil
}

func (r *Repo) ChangePassword(_ context.Context, userID string, oldHash, newHash, keepSession []byte, _ time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if old, ok := r.passwords[userID]; !ok || !bytes.Equal(old, oldHash) {
		return false, nil
	}
	r.passwords[userID] = newHash
	r.revokeSignIns(userID, keepSession)
	return true, nil
}

func (r *Repo) ConfirmEmail(_ context.Context, code auth.EmailCode, at time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.takeEmailCode(code, at) {
		return false, nil
	}
	u := r.users[code.UserID]
	u.EmailVerified = true
	r.users[u.ID] = u
	return true, nil
}

var _ auth.Repo = (*Repo)(nil)
