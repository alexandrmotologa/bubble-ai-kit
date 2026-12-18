package metering

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// Plan represents a Bubble tenant subscription tier.
type Plan string

const (
	PlanFree       Plan = "free"
	PlanPro        Plan = "pro"
	PlanEnterprise Plan = "enterprise"
)

// PlanSpec defines deterministic request, token, and routing policies per plan.
type PlanSpec struct {
	Plan            Plan   `json:"plan"`
	DailyRequests   int    `json:"dailyRequests"`
	MaxInputTokens  int    `json:"maxInputTokens"`
	FailoverEnabled bool   `json:"failoverEnabled"`
	BYOKAllowed     bool   `json:"byokAllowed"`
	ModelTier       string `json:"modelTier"`
}

// UsageSnapshot summarizes remaining daily quota for a Bubble user.
type UsageSnapshot struct {
	AppID             string `json:"appId"`
	UserID            string `json:"userId"`
	Plan              Plan   `json:"plan"`
	UsageDate         string `json:"usageDate"`
	RequestsUsed      int    `json:"requestsUsed"`
	DailyLimit        int    `json:"dailyLimit"`
	CreditsRemaining  int    `json:"creditsRemaining"`
	TokensUsed        int    `json:"tokensUsed"`
	MaxInputTokens    int    `json:"maxInputTokens"`
	TimeoutBudgetMs   int    `json:"timeoutBudgetMs"`
	FailoverAvailable bool   `json:"failoverAvailable"`
}

// NormalizePlan maps arbitrary Bubble header values into a valid Plan.
func NormalizePlan(raw string) Plan {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "pro", "growth", "paid":
		return PlanPro
	case "enterprise", "ent", "scale":
		return PlanEnterprise
	default:
		return PlanFree
	}
}

// SpecForPlan returns the deterministic policy for a Plan.
func SpecForPlan(p Plan) PlanSpec {
	switch p {
	case PlanPro:
		return PlanSpec{
			Plan:            PlanPro,
			DailyRequests:   500,
			MaxInputTokens:  8000,
			FailoverEnabled: true,
			BYOKAllowed:     false,
			ModelTier:       "balanced",
		}
	case PlanEnterprise:
		return PlanSpec{
			Plan:            PlanEnterprise,
			DailyRequests:   5000,
			MaxInputTokens:  32000,
			FailoverEnabled: true,
			BYOKAllowed:     true,
			ModelTier:       "priority",
		}
	default:
		return PlanSpec{
			Plan:            PlanFree,
			DailyRequests:   25,
			MaxInputTokens:  2000,
			FailoverEnabled: false,
			BYOKAllowed:     false,
			ModelTier:       "fast",
		}
	}
}

// EstimateTokens computes a deterministic token count from prompt byte length.
func EstimateTokens(text string) int {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return 0
	}
	return (len(trimmed) + 3) / 4
}

// TimeoutBudget returns a bounded execution deadline strictly below Bubble's 30s limit.
func TimeoutBudget(requestedMs int) time.Duration {
	budget := 18000
	if env := strings.TrimSpace(os.Getenv("BUBBLEKIT_TIMEOUT_MS")); env != "" {
		if parsed, err := strconv.Atoi(env); err == nil && parsed > 0 {
			budget = parsed
		}
	}
	if requestedMs > 0 {
		budget = requestedMs
	}
	if budget < 1000 {
		budget = 1000
	}
	if budget > 25000 {
		budget = 25000
	}
	return time.Duration(budget) * time.Millisecond
}
