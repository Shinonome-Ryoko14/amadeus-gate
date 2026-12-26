package catalog

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeModelCache struct {
	mu        sync.Mutex
	values    map[string]*Model
	hits      map[string]bool
	setTTLs   map[string]time.Duration
	deleted   []string
	getErr    error
	setErr    error
	deleteErr error
}

func newFakeModelCache() *fakeModelCache {
	return &fakeModelCache{
		values:  make(map[string]*Model),
		hits:    make(map[string]bool),
		setTTLs: make(map[string]time.Duration),
	}
}

func (f *fakeModelCache) Get(_ context.Context, key string) (*Model, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return nil, false, f.getErr
	}
	if !f.hits[key] {
		return nil, false, nil
	}
	return f.values[key], true, nil
}

func (f *fakeModelCache) Set(_ context.Context, key string, m *Model, ttl time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.setErr != nil {
		return f.setErr
	}
	f.values[key] = m
	f.hits[key] = true
	f.setTTLs[key] = ttl
	return nil
}

func (f *fakeModelCache) Delete(_ context.Context, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deleteErr != nil {
		return f.deleteErr
	}
	delete(f.values, key)
	delete(f.hits, key)
	f.deleted = append(f.deleted, key)
	return nil
}

type stubModelRepo struct {
	model     *Model
	getCalls  atomic.Int32
	delay     time.Duration
	createdID uint64
	createErr error
	getErr    error
}

func (s *stubModelRepo) Create(_ context.Context, _ *Model) (uint64, error) {
	return s.createdID, s.createErr
}

func (s *stubModelRepo) GetByKey(_ context.Context, _ string) (*Model, error) {
	s.getCalls.Add(1)
	if s.delay > 0 {
		time.Sleep(s.delay)
	}
	return s.model, s.getErr
}

func (s *stubModelRepo) List(_ context.Context, _, _ int) ([]*Model, error) { return nil, nil }
func (s *stubModelRepo) Count(_ context.Context) (int64, error)             { return 0, nil }

func TestCachedGetByKeyHitMissNullAndFallback(t *testing.T) {
	const ttl = 5 * time.Minute
	const nullTTL = time.Minute

	t.Run("hit", func(t *testing.T) {
		cached := &Model{ModelKey: "mock-gpt"}
		repo := &stubModelRepo{model: &Model{ModelKey: "from-db"}}
		cache := newFakeModelCache()
		cache.values["mock-gpt"] = cached
		cache.hits["mock-gpt"] = true

		r := NewCachedRepository(repo, cache, ttl, nullTTL)
		got, err := r.GetByKey(context.Background(), "mock-gpt")
		if err != nil || got != cached || repo.getCalls.Load() != 0 {
			t.Fatalf("got=(%v,%v) calls=%d", got, err, repo.getCalls.Load())
		}
	})

	t.Run("miss fills with jittered ttl", func(t *testing.T) {
		dbModel := &Model{ModelKey: "deepseek-chat"}
		repo := &stubModelRepo{model: dbModel}
		cache := newFakeModelCache()

		r := NewCachedRepository(repo, cache, ttl, nullTTL)
		got, err := r.GetByKey(context.Background(), "deepseek-chat")
		if err != nil || got != dbModel || repo.getCalls.Load() != 1 {
			t.Fatalf("got=(%v,%v) calls=%d", got, err, repo.getCalls.Load())
		}
		gotTTL := cache.setTTLs["deepseek-chat"]
		minTTL := time.Duration(float64(ttl) * 0.85)
		maxTTL := time.Duration(float64(ttl) * 1.15)
		if gotTTL < minTTL || gotTTL > maxTTL {
			t.Errorf("jittered TTL = %s, want in [%s, %s]", gotTTL, minTTL, maxTTL)
		}
	})

	t.Run("not found caches null", func(t *testing.T) {
		repo := &stubModelRepo{model: nil}
		cache := newFakeModelCache()

		r := NewCachedRepository(repo, cache, ttl, nullTTL)
		got, err := r.GetByKey(context.Background(), "missing")
		if err != nil || got != nil {
			t.Fatalf("got=(%v,%v), want (nil,nil)", got, err)
		}
		if !cache.hits["missing"] || cache.values["missing"] != nil || cache.setTTLs["missing"] != nullTTL {
			t.Errorf("negative cache mismatch: hit=%v val=%v ttl=%s", cache.hits["missing"], cache.values["missing"], cache.setTTLs["missing"])
		}
	})

	t.Run("redis error degrades to db", func(t *testing.T) {
		dbModel := &Model{ModelKey: "gpt-4o-mini"}
		repo := &stubModelRepo{model: dbModel}
		cache := newFakeModelCache()
		cache.getErr = errors.New("redis down")

		r := NewCachedRepository(repo, cache, ttl, nullTTL)
		got, err := r.GetByKey(context.Background(), "gpt-4o-mini")
		if err != nil || got != dbModel || repo.getCalls.Load() != 1 {
			t.Fatalf("got=(%v,%v) calls=%d", got, err, repo.getCalls.Load())
		}
	})

	t.Run("create invalidates negative cache", func(t *testing.T) {
		repo := &stubModelRepo{createdID: 11}
		cache := newFakeModelCache()
		r := NewCachedRepository(repo, cache, ttl, nullTTL)

		id, err := r.Create(context.Background(), &Model{ModelKey: "fresh-model"})
		if err != nil || id != 11 {
			t.Fatalf("Create() = (%d,%v)", id, err)
		}
		if !slices.Contains(cache.deleted, "fresh-model") {
			t.Errorf("expected fresh-model cache deleted, got %v", cache.deleted)
		}
	})
}

func TestCachedGetByKeySingleflightCoalescesConcurrentMisses(t *testing.T) {
	dbModel := &Model{ModelKey: "hot-model"}
	repo := &stubModelRepo{model: dbModel, delay: 40 * time.Millisecond}
	cache := newFakeModelCache()

	r := NewCachedRepository(repo, cache, 5*time.Minute, time.Minute)

	const concurrency = 20
	var wg sync.WaitGroup
	wg.Add(concurrency)
	for range concurrency {
		go func() {
			defer wg.Done()
			got, err := r.GetByKey(context.Background(), "hot-model")
			if err != nil || got != dbModel {
				t.Errorf("GetByKey() = (%v,%v), want %v", got, err, dbModel)
			}
		}()
	}
	wg.Wait()

	if calls := repo.getCalls.Load(); calls != 1 {
		t.Errorf("repo.GetByKey calls = %d, want 1 (singleflight should coalesce)", calls)
	}
}

func TestModelIntegerMicrosPricing(t *testing.T) {
	m := &Model{
		InputMicrosPer1M:  140_000, // $0.14 / 1M input
		OutputMicrosPer1M: 280_000, // $0.28 / 1M output
		DefaultMaxTokens:  2048,
	}

	// 10 prompt + 10 completion -> ceil(1.4) + ceil(2.8) = 2 + 3 = 5 micro-USD（不会归零）
	if cost := m.CalculateCostMicros(10, 10); cost != 5 {
		t.Errorf("CalculateCostMicros(10,10) = %d, want 5", cost)
	}
	// 1M prompt + 1M completion -> 420,000 micro-USD ($0.42)
	if cost := m.CalculateCostMicros(1_000_000, 1_000_000); cost != 420_000 {
		t.Errorf("CalculateCostMicros(1M,1M) = %d, want 420000", cost)
	}
	// 给定 $0.0001 (100 micro-USD)，输入 100 tokens (14 micro-USD)，剩余 86 micro-USD -> floor(86 * 1e6 / 280000) = 307 tokens
	if maxTok := m.MaxOutputTokensForBudget(100, 100); maxTok != 307 {
		t.Errorf("MaxOutputTokensForBudget(100,100) = %d, want 307", maxTok)
	}
}
