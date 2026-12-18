package store

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/alexandrmotologa/bubble-ai-kit/internal/metering"
	"github.com/alexandrmotologa/bubble-ai-kit/internal/repair"
)

// MemoryStore provides a thread-safe in-memory store when Supabase credentials are absent.
type MemoryStore struct {
	mu         sync.RWMutex
	schemas    map[string]map[string]repair.SchemaSpec
	usage      map[string]map[string]*usageRecord
	logs       map[string][]ExecutionLog
	rateLimits map[string]int
}

type usageRecord struct {
	AppID        string
	UserID       string
	Plan         metering.Plan
	UsageDate    string
	RequestsUsed int
	TokensUsed   int
}

// NewMemoryStore allocates an empty MemoryStore that lazily seeds sessions.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		schemas:    make(map[string]map[string]repair.SchemaSpec),
		usage:      make(map[string]map[string]*usageRecord),
		logs:       make(map[string][]ExecutionLog),
		rateLimits: make(map[string]int),
	}
}

func (m *MemoryStore) BackendName() string {
	return "memory"
}

func (m *MemoryStore) ensureSeedLocked(sessionKey string) {
	if _, ok := m.schemas[sessionKey]; !ok {
		now := time.Now().UTC().Format(time.RFC3339)
		sess := make(map[string]repair.SchemaSpec)
		for _, s := range DefaultSeedSchemas() {
			s.UpdatedAt = now
			sess[s.Slug] = s
		}
		m.schemas[sessionKey] = sess
	}
	if _, ok := m.usage[sessionKey]; !ok {
		today := time.Now().UTC().Format("2006-01-02")
		m.usage[sessionKey] = map[string]*usageRecord{
			"acme-crm-bubble|usr_free_1042|" + today: {
				AppID:        "acme-crm-bubble",
				UserID:       "usr_free_1042",
				Plan:         metering.PlanFree,
				UsageDate:    today,
				RequestsUsed: 19,
				TokensUsed:   1420,
			},
			"acme-crm-bubble|usr_pro_2088|" + today: {
				AppID:        "acme-crm-bubble",
				UserID:       "usr_pro_2088",
				Plan:         metering.PlanPro,
				UsageDate:    today,
				RequestsUsed: 42,
				TokensUsed:   18450,
			},
		}
	}
}

func (m *MemoryStore) ListSchemas(_ context.Context, sessionKey string) ([]repair.SchemaSpec, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSeedLocked(sessionKey)

	out := make([]repair.SchemaSpec, 0, len(m.schemas[sessionKey]))
	for _, s := range m.schemas[sessionKey] {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Slug < out[j].Slug
	})
	return out, nil
}

func (m *MemoryStore) GetSchema(_ context.Context, sessionKey, slug string) (repair.SchemaSpec, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSeedLocked(sessionKey)

	s, ok := m.schemas[sessionKey][slug]
	if !ok {
		return repair.SchemaSpec{}, ErrNotFound
	}
	return s, nil
}

func (m *MemoryStore) UpsertSchema(_ context.Context, sessionKey string, s repair.SchemaSpec) (repair.SchemaSpec, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSeedLocked(sessionKey)

	if existing, ok := m.schemas[sessionKey][s.Slug]; ok && s.Version <= existing.Version {
		s.Version = existing.Version
	}
	s.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	m.schemas[sessionKey][s.Slug] = s
	return s, nil
}

func (m *MemoryStore) PublishSchema(_ context.Context, sessionKey, slug string) (repair.SchemaSpec, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSeedLocked(sessionKey)

	s, ok := m.schemas[sessionKey][slug]
	if !ok {
		return repair.SchemaSpec{}, ErrNotFound
	}
	s.Status = "PUBLISHED"
	s.Version++
	s.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	m.schemas[sessionKey][slug] = s
	return s, nil
}

func (m *MemoryStore) ConsumeQuota(_ context.Context, sessionKey, appID, userID string, plan metering.Plan, tokens int) (metering.UsageSnapshot, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSeedLocked(sessionKey)

	today := time.Now().UTC().Format("2006-01-02")
	key := appID + "|" + userID + "|" + today
	rec, ok := m.usage[sessionKey][key]
	if !ok {
		rec = &usageRecord{
			AppID:     appID,
			UserID:    userID,
			Plan:      plan,
			UsageDate: today,
		}
		m.usage[sessionKey][key] = rec
	}
	rec.Plan = plan
	spec := metering.SpecForPlan(plan)

	if rec.RequestsUsed >= spec.DailyRequests {
		return buildSnapshot(rec, spec), false, nil
	}
	rec.RequestsUsed++
	rec.TokensUsed += tokens
	return buildSnapshot(rec, spec), true, nil
}

func (m *MemoryStore) ListUsage(_ context.Context, sessionKey string) ([]metering.UsageSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureSeedLocked(sessionKey)

	out := make([]metering.UsageSnapshot, 0, len(m.usage[sessionKey]))
	for _, rec := range m.usage[sessionKey] {
		out = append(out, buildSnapshot(rec, metering.SpecForPlan(rec.Plan)))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UserID < out[j].UserID
	})
	return out, nil
}

func (m *MemoryStore) AppendLog(_ context.Context, sessionKey string, entry ExecutionLog) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if entry.ID == "" {
		entry.ID = fmt.Sprintf("log_%d", time.Now().UTC().UnixNano())
	}
	if entry.CreatedAt == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	list := append([]ExecutionLog{entry}, m.logs[sessionKey]...)
	if len(list) > 50 {
		list = list[:50]
	}
	m.logs[sessionKey] = list
	return nil
}

func (m *MemoryStore) ListLogs(_ context.Context, sessionKey string, limit int) ([]ExecutionLog, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	list := m.logs[sessionKey]
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	cp := make([]ExecutionLog, len(list))
	copy(cp, list)
	return cp, nil
}

func (m *MemoryStore) CheckRateLimit(_ context.Context, scopeKey string, maxPerMinute int) (bool, error) {
	if maxPerMinute <= 0 {
		return true, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	bucket := time.Now().UTC().Format("200601021504")
	key := scopeKey + "|" + bucket
	m.rateLimits[key]++
	return m.rateLimits[key] <= maxPerMinute, nil
}

func buildSnapshot(rec *usageRecord, spec metering.PlanSpec) metering.UsageSnapshot {
	remaining := spec.DailyRequests - rec.RequestsUsed
	if remaining < 0 {
		remaining = 0
	}
	return metering.UsageSnapshot{
		AppID:             rec.AppID,
		UserID:            rec.UserID,
		Plan:              rec.Plan,
		UsageDate:         rec.UsageDate,
		RequestsUsed:      rec.RequestsUsed,
		DailyLimit:        spec.DailyRequests,
		CreditsRemaining:  remaining,
		TokensUsed:        rec.TokensUsed,
		MaxInputTokens:    spec.MaxInputTokens,
		TimeoutBudgetMs:   int(metering.TimeoutBudget(0).Milliseconds()),
		FailoverAvailable: spec.FailoverEnabled,
	}
}
