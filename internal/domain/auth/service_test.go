package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/errs"
	"github.com/Shinonome-Ryoko14/amadeus-gate/internal/jwt"
)

type fakeRepo struct {
	users      map[string]*User
	keysByHash map[string]*APIKey
	keysByID   map[uint64]*APIKey
	nextUserID uint64
	nextKeyID  uint64
	createErr  error
	getErr     error
}

var _ Repository = (*fakeRepo)(nil)

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		users:      make(map[string]*User),
		keysByHash: make(map[string]*APIKey),
		keysByID:   make(map[uint64]*APIKey),
	}
}

func (f *fakeRepo) CreateUserWithWallet(_ context.Context, u *User) (uint64, error) {
	if f.createErr != nil {
		return 0, f.createErr
	}
	if _, exists := f.users[u.Username]; exists {
		return 0, errs.New(errs.CodeUserExists, "username already exists", http.StatusConflict)
	}
	f.nextUserID++
	cp := *u
	cp.ID = f.nextUserID
	f.users[cp.Username] = &cp
	return cp.ID, nil
}

func (f *fakeRepo) GetUserByUsername(_ context.Context, username string) (*User, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.users[username], nil
}

func (f *fakeRepo) CreateAPIKey(_ context.Context, k *APIKey) (uint64, error) {
	f.nextKeyID++
	cp := *k
	cp.ID = f.nextKeyID
	f.keysByHash[cp.KeyHash] = &cp
	f.keysByID[cp.ID] = &cp
	return cp.ID, nil
}

func (f *fakeRepo) GetAPIKeyByHash(_ context.Context, hash string) (*APIKey, error) {
	return f.keysByHash[hash], nil
}

func (f *fakeRepo) ListAPIKeysByUser(_ context.Context, userID uint64) ([]*APIKey, error) {
	var out []*APIKey
	for _, k := range f.keysByID {
		if k.UserID == userID {
			out = append(out, k)
		}
	}
	return out, nil
}

func (f *fakeRepo) RevokeAPIKey(_ context.Context, userID, keyID uint64) (string, error) {
	k, ok := f.keysByID[keyID]
	if !ok || k.UserID != userID {
		return "", ErrAPIKeyNotFound
	}
	k.Status = APIKeyStatusRevoked
	return k.KeyHash, nil
}

type fakeKeyCache struct {
	data    map[string]*APIKey
	deleted []string
}

func newFakeKeyCache() *fakeKeyCache {
	return &fakeKeyCache{data: make(map[string]*APIKey)}
}

func (c *fakeKeyCache) Get(_ context.Context, h string) (*APIKey, bool, error) {
	k, ok := c.data[h]
	return k, ok, nil
}

func (c *fakeKeyCache) Set(_ context.Context, h string, k *APIKey, _ time.Duration) error {
	c.data[h] = k
	return nil
}

func (c *fakeKeyCache) Delete(_ context.Context, h string) error {
	delete(c.data, h)
	c.deleted = append(c.deleted, h)
	return nil
}

func appErrCode(t *testing.T, err error) errs.Code {
	t.Helper()
	var appErr *errs.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("error = %v, want *errs.AppError", err)
	}
	return appErr.Code
}

func TestRegisterAndLoginFlow(t *testing.T) {
	repo := newFakeRepo()
	mgr := jwt.NewManager("0123456789abcdef0123456789abcdef", time.Hour, "amadeus-gate")
	svc := NewService(repo, mgr, nil)

	uid, err := svc.Register(context.Background(), "okabe", "el-psy-kongroo")
	if err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if uid == 0 {
		t.Fatal("Register() returned id=0")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(repo.users["okabe"].PasswordHash), []byte("el-psy-kongroo")); err != nil {
		t.Fatalf("stored password hash invalid: %v", err)
	}

	token, err := svc.Login(context.Background(), "okabe", "el-psy-kongroo")
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	claims, err := mgr.Parse(token)
	if err != nil || claims.UserID != uid {
		t.Fatalf("Parse() = (%+v, %v), want uid=%d", claims, err, uid)
	}

	_, missingErr := svc.Login(context.Background(), "nobody", "el-psy-kongroo")
	_, wrongErr := svc.Login(context.Background(), "okabe", "wrong-password")
	if appErrCode(t, missingErr) != errs.CodeLoginFailed || appErrCode(t, wrongErr) != errs.CodeLoginFailed {
		t.Errorf("login failure codes = (%v, %v), want CodeLoginFailed", missingErr, wrongErr)
	}
}

func TestAPIKeyLifecycleAndCacheInvalidation(t *testing.T) {
	repo := newFakeRepo()
	cache := newFakeKeyCache()
	mgr := jwt.NewManager("0123456789abcdef0123456789abcdef", time.Hour, "amadeus-gate")
	svc := NewService(repo, mgr, cache)

	res, err := svc.CreateAPIKey(context.Background(), CreateAPIKeyInput{
		UserID:            7,
		Name:              "coding-agent-1",
		BudgetLimitMicros: 5_000_000,
		RPMLimit:          120,
	})
	if err != nil {
		t.Fatalf("CreateAPIKey() error = %v", err)
	}
	if !strings.HasPrefix(res.PlaintextKey, "ag-") {
		t.Fatalf("PlaintextKey = %q, want ag- prefix", res.PlaintextKey)
	}
	if res.Key.KeyHash != HashAPIKey(res.PlaintextKey) {
		t.Errorf("stored key hash mismatch")
	}

	// 首次鉴权走 DB 并回填缓存
	info, err := svc.AuthenticateKey(context.Background(), res.PlaintextKey)
	if err != nil {
		t.Fatalf("AuthenticateKey() error = %v", err)
	}
	if info.UserID != 7 || info.KeyID != res.Key.ID || info.BudgetLimitMicros != 5_000_000 || info.RPMLimit != 120 {
		t.Errorf("auth info = %+v, unexpected values", info)
	}
	if _, cached := cache.data[res.Key.KeyHash]; !cached {
		t.Errorf("expected key to be cached after first auth")
	}

	// 吊销后应清理缓存并拒绝后续请求
	if err := svc.RevokeAPIKey(context.Background(), 7, res.Key.ID); err != nil {
		t.Fatalf("RevokeAPIKey() error = %v", err)
	}
	if _, stillCached := cache.data[res.Key.KeyHash]; stillCached {
		t.Errorf("expected cache invalidated after revoke")
	}
	if _, err := svc.AuthenticateKey(context.Background(), res.PlaintextKey); appErrCode(t, err) != errs.CodeAPIKeyRevoked {
		t.Errorf("AuthenticateKey() after revoke = %v, want CodeAPIKeyRevoked", err)
	}
}
