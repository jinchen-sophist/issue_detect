package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/go-defect-checker/internal/llm"
	"github.com/go-defect-checker/internal/syntax"
)

// ValidatorAgent runs a 4-pass validation pipeline to improve precision.
type ValidatorAgent struct {
	llmClient *llm.Client
}

// NewValidatorAgent creates a new validator agent.
func NewValidatorAgent(client *llm.Client) *ValidatorAgent {
	return &ValidatorAgent{llmClient: client}
}

// Name returns the agent's identifier.
func (a *ValidatorAgent) Name() string { return "validator" }

// Validate runs the 4-pass validation on all candidates and returns validated defects.
func (a *ValidatorAgent) Validate(ctx context.Context, candidates []DefectCandidate, unitMap map[string]syntax.ChangeUnit) ([]ValidatedDefect, error) {
	var validated []ValidatedDefect

	for i := range candidates {
		c := candidates[i]
		unit := unitMap[c.ChangeUnitID]

		vd, err := a.validateOne(ctx, c, unit)
		if err != nil {
			// On error, include with no modification
			validated = append(validated, ValidatedDefect{
				DefectCandidate:  c,
				ValidationNotes:  fmt.Sprintf("validation failed: %v", err),
				CounterArguments: []string{},
			})
			continue
		}
		validated = append(validated, *vd)
	}

	return validated, nil
}

// validateOne runs all 4 passes on a single candidate.
func (a *ValidatorAgent) validateOne(ctx context.Context, c DefectCandidate, unit syntax.ChangeUnit) (*ValidatedDefect, error) {
	vd := &ValidatedDefect{
		DefectCandidate:  c,
		CounterArguments: []string{},
	}

	// Pass 1: Counter-argument generation
	delta1, counterArgs, err := a.pass1CounterArgument(ctx, c, unit)
	if err == nil {
		vd.Confidence += delta1
		vd.CounterArguments = counterArgs
	}

	// Pass 2: Test coverage analysis
	delta2, testNote, err := a.pass2TestCoverage(ctx, c, unit)
	if err == nil {
		vd.Confidence += delta2
		vd.TestCoverage = testNote
	}

	// Pass 3: Second opinion (only for medium confidence)
	if c.Confidence >= 0.5 && c.Confidence < 0.75 {
		delta3, err := a.pass3SecondOpinion(ctx, c, unit)
		if err == nil {
			vd.Confidence += delta3
			if delta3 < 0 {
				vd.Uncertainty.Level = UncertaintyHigh
				vd.Uncertainty.Reasons = append(vd.Uncertainty.Reasons, "inconsistent second opinion")
			}
		}
	}

	// Pass 4: Uncertainty re-assessment
	newUncertainty, notes, err := a.pass4UncertaintyAssessment(ctx, c, unit)
	if err == nil {
		vd.Uncertainty = newUncertainty
		vd.ValidationNotes = notes
	}

	// Clamp confidence to [0, 1]
	if vd.Confidence < 0 {
		vd.Confidence = 0
	}
	if vd.Confidence > 1.0 {
		vd.Confidence = 1.0
	}

	vd.ConfidenceDelta = vd.Confidence - c.Confidence
	vd.Score = ComputeScore(vd)

	return vd, nil
}

// pass1CounterArgument asks the LLM to argue against the defect.
func (a *ValidatorAgent) pass1CounterArgument(ctx context.Context, c DefectCandidate, unit syntax.ChangeUnit) (float64, []string, error) {
	prompt := fmt.Sprintf(`You are a defensive code reviewer. A defect has been reported:

Title: %s
Description: %s
Evidence: %s
Confidence: %.2f

Code context:
%s

Task: Generate counter-arguments for why this defect might NOT be real.
Consider: framework protections, upstream validation, context-specific invariants, test coverage.

Return JSON:
{
  "counter_arguments": ["arg1", "arg2"],
  "confidence_adjustment": -0.15,
  "explanation": "brief explanation"
}

confidence_adjustment should be negative if the defect is less likely, positive if more likely.
Range: [-0.3, +0.1]`,
		c.Title, c.Description, c.Evidence, c.Confidence, unitContext(unit))

	var resp struct {
		CounterArguments     []string `json:"counter_arguments"`
		ConfidenceAdjustment float64  `json:"confidence_adjustment"`
		Explanation          string   `json:"explanation"`
	}

	if err := a.llmClient.ChatJSON(ctx, []llm.Message{
		{Role: "user", Content: prompt},
	}, &resp); err != nil {
		return 0, nil, err
	}

	// Clamp adjustment
	adj := resp.ConfidenceAdjustment
	if adj < -0.3 {
		adj = -0.3
	}
	if adj > 0.1 {
		adj = 0.1
	}

	return adj, resp.CounterArguments, nil
}

// pass2TestCoverage checks if existing tests cover the defect path.
func (a *ValidatorAgent) pass2TestCoverage(ctx context.Context, c DefectCandidate, unit syntax.ChangeUnit) (float64, string, error) {
	// Check if there are callees that suggest test utilities
	hasTestIndicators := strings.Contains(unit.NewCode, "_test") ||
		strings.Contains(unit.NewCode, "testing.T") ||
		strings.Contains(unit.NewCode, "testify")

	if hasTestIndicators {
		return 0, "test utilities present in code context", nil
	}

	prompt := fmt.Sprintf(`Analyze if the following defect is likely covered by existing tests:

Defect: %s
Description: %s
Code:
%s

Based on code structure and common Go testing patterns, estimate test coverage for this defect path.
Return JSON:
{
  "coverage_assessment": "none|partial|full",
  "confidence_adjustment": 0.0,
  "notes": "explanation"
}

If full coverage: confidence_adjustment = -0.10 (defect less likely to be real issue)
If partial: confidence_adjustment = -0.05
If none: confidence_adjustment = 0.0`,
		c.Title, c.Description, unit.NewCode)

	var resp struct {
		CoverageAssessment   string  `json:"coverage_assessment"`
		ConfidenceAdjustment float64 `json:"confidence_adjustment"`
		Notes                string  `json:"notes"`
	}

	if err := a.llmClient.ChatJSON(ctx, []llm.Message{
		{Role: "user", Content: prompt},
	}, &resp); err != nil {
		return 0, "", err
	}

	adj := resp.ConfidenceAdjustment
	if adj < -0.15 {
		adj = -0.15
	}
	if adj > 0 {
		adj = 0
	}

	return adj, resp.Notes, nil
}

// pass3SecondOpinion re-evaluates a medium-confidence defect with a different prompt template.
func (a *ValidatorAgent) pass3SecondOpinion(ctx context.Context, c DefectCandidate, unit syntax.ChangeUnit) (float64, error) {
	prompt := fmt.Sprintf(`Review this potential code defect from first principles (ignore previous analysis):

Code change in %s:
%s

Reported issue: %s

Question: Is "%s" a genuine defect that would cause problems in production?
Answer with JSON:
{
  "is_genuine_defect": true,
  "confidence": 0.7,
  "reasoning": "brief reasoning"
}`,
		unit.File, unit.NewCode, c.Description, c.Title)

	var resp struct {
		IsGenuineDefect bool    `json:"is_genuine_defect"`
		Confidence      float64 `json:"confidence"`
		Reasoning       string  `json:"reasoning"`
	}

	if err := a.llmClient.ChatJSON(ctx, []llm.Message{
		{Role: "user", Content: prompt},
	}, &resp); err != nil {
		return 0, err
	}

	// Compare with original confidence
	if !resp.IsGenuineDefect {
		return -0.15, nil // second opinion disagrees
	}
	delta := resp.Confidence - c.Confidence
	if delta < -0.2 {
		delta = -0.2
	}
	if delta > 0.15 {
		delta = 0.15
	}
	return delta, nil
}

// pass4UncertaintyAssessment re-evaluates the uncertainty level.
func (a *ValidatorAgent) pass4UncertaintyAssessment(ctx context.Context, c DefectCandidate, unit syntax.ChangeUnit) (Uncertainty, string, error) {
	prompt := fmt.Sprintf(`Assess the uncertainty of this defect detection:

Defect: %s (confidence: %.2f)
Category: %s / %s
Code: %s

Rate uncertainty considering:
- Code complexity and readability
- Number of execution paths involved
- Dependency on runtime state
- Presence of external systems

Return JSON:
{
  "uncertainty_level": "LOW|MEDIUM|HIGH",
  "reasons": ["reason1"],
  "notes": "summary"
}`,
		c.Title, c.Confidence, c.Category, c.Severity, unit.NewCode)

	var resp struct {
		UncertaintyLevel string   `json:"uncertainty_level"`
		Reasons          []string `json:"reasons"`
		Notes            string   `json:"notes"`
	}

	if err := a.llmClient.ChatJSON(ctx, []llm.Message{
		{Role: "user", Content: prompt},
	}, &resp); err != nil {
		return c.Uncertainty, "", err
	}

	unc := Uncertainty{
		Level:   parseUncertainty(resp.UncertaintyLevel),
		Reasons: resp.Reasons,
	}
	if unc.Reasons == nil {
		unc.Reasons = []string{}
	}
	return unc, resp.Notes, nil
}
