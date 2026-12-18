package metering

import "testing"

func TestPlanSpecsAndClamping(t *testing.T) {
	if NormalizePlan("FREE") != PlanFree {
		t.Fatalf("expected free plan")
	}
	if NormalizePlan("pro") != PlanPro {
		t.Fatalf("expected pro plan")
	}
	if NormalizePlan("Enterprise") != PlanEnterprise {
		t.Fatalf("expected enterprise plan")
	}

	free := SpecForPlan(PlanFree)
	pro := SpecForPlan(PlanPro)
	if free.DailyRequests != 25 || free.MaxInputTokens != 2000 || free.FailoverEnabled {
		t.Fatalf("unexpected free spec: %+v", free)
	}
	if pro.DailyRequests != 500 || pro.MaxInputTokens != 8000 || !pro.FailoverEnabled {
		t.Fatalf("unexpected pro spec: %+v", pro)
	}

	if TimeoutBudget(90000).Milliseconds() != 25000 {
		t.Fatalf("expected timeout budget clamped to 25000ms")
	}
	if TimeoutBudget(0).Milliseconds() != 18000 {
		t.Fatalf("expected default timeout budget 18000ms")
	}
}
