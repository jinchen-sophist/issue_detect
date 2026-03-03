package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/go-defect-checker/internal/llm"
	"github.com/go-defect-checker/internal/prd"
	"github.com/go-defect-checker/internal/syntax"
)

// BusinessAgent detects business logic defects: PRD inconsistency, boundary conditions, idempotency, transactions.
type BusinessAgent struct {
	llmClient *llm.Client
}

// NewBusinessAgent creates a new business defect agent.
func NewBusinessAgent(client *llm.Client) *BusinessAgent {
	return &BusinessAgent{llmClient: client}
}

// Name returns the agent's identifier.
func (a *BusinessAgent) Name() string { return "business" }

const businessSystemPrompt = `You are an expert Go backend engineer specializing in business logic and product requirements.
Analyze the provided Go code changes for BUSINESS LOGIC defects only.

Focus on these defect categories:
1. PRD INCONSISTENCY: code behavior contradicts documented requirements
2. BOUNDARY CONDITIONS: missing input validation, off-by-one errors, edge cases not handled
3. IDEMPOTENCY: non-idempotent operations that should be idempotent (payment, order, deduplication)
4. TRANSACTION INTEGRITY: missing transactions, wrong isolation levels, partial updates
5. BUSINESS RULES: hard-coded values that should be configurable, missing rate limiting, wrong status transitions
6. DATA CONSISTENCY: wrong field updates, stale read patterns, cache inconsistency
7. CALL CHAIN: handler misses downstream effect, wrong service call sequence

For each defect, consider:
- Does the code match the stated feature specification?
- What business impact occurs if this defect reaches production?
- Is there existing protection (upstream validation, framework middleware)?

Be thorough but accurate. Prefer higher recall — report defects with confidence >= 0.30.`

// Detect runs business defect detection on the given change units.
func (a *BusinessAgent) Detect(ctx context.Context, units []syntax.ChangeUnit, features []prd.FeatureSpec, out *[]DefectCandidate, mu *sync.Mutex) error {
	featureContext := buildFeatureContext(features)

	for _, unit := range units {
		candidates, err := a.detectUnit(ctx, unit, featureContext)
		if err != nil {
			continue
		}
		if len(candidates) > 0 {
			mu.Lock()
			*out = append(*out, candidates...)
			mu.Unlock()
		}
	}
	return nil
}

func (a *BusinessAgent) detectUnit(ctx context.Context, unit syntax.ChangeUnit, featureContext string) ([]DefectCandidate, error) {
	var sb strings.Builder
	sb.WriteString("Analyze this Go code change for business logic defects:\n\n")
	sb.WriteString(unitContext(unit))

	if featureContext != "" {
		sb.WriteString("\n## PRODUCT REQUIREMENTS CONTEXT\n")
		sb.WriteString(featureContext)
	}

	sb.WriteString("\n")
	sb.WriteString(defectPromptSuffix)

	return detectWithLLM(ctx, a.llmClient, businessSystemPrompt, sb.String(), unit, CategoryBusiness)
}

func buildFeatureContext(features []prd.FeatureSpec) string {
	if len(features) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, f := range features {
		fmt.Fprintf(&sb, "Feature %s: %s\n  %s\n", f.ID, f.Title, f.Description)
		for _, rule := range f.Rules {
			fmt.Fprintf(&sb, "  Rule: %s\n", rule)
		}
		for _, c := range f.Constraints {
			fmt.Fprintf(&sb, "  Constraint: %s\n", c)
		}
	}
	return sb.String()
}
