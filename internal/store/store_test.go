package store

import (
	"context"
	"testing"

	"github.com/alexandrmotologa/bubble-ai-kit/internal/metering"
)

func TestMemoryStoreQuotaAndPublish(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()

	schemas, err := st.ListSchemas(ctx, "sess-1")
	if err != nil || len(schemas) != 3 {
		t.Fatalf("expected 3 seeded schemas, got %d (err=%v)", len(schemas), err)
	}

	pub, err := st.PublishSchema(ctx, "sess-1", "support-triage")
	if err != nil || pub.Status != "PUBLISHED" || pub.Version != 2 {
		t.Fatalf("expected published v2, got %+v (err=%v)", pub, err)
	}

	for i := 0; i < 25; i++ {
		snap, ok, err := st.ConsumeQuota(ctx, "sess-1", "app-1", "free-user", metering.PlanFree, 100)
		if err != nil || !ok {
			t.Fatalf("expected request %d allowed, ok=%v err=%v snap=%+v", i+1, ok, err, snap)
		}
	}
	snap, ok, err := st.ConsumeQuota(ctx, "sess-1", "app-1", "free-user", metering.PlanFree, 100)
	if err != nil || ok || snap.CreditsRemaining != 0 {
		t.Fatalf("expected 26th free request blocked, ok=%v snap=%+v", ok, snap)
	}
}
