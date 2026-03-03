package agent

import (
	"context"
	"fmt"
	"sync"

	"github.com/go-defect-checker/internal/llm"
	"github.com/go-defect-checker/internal/syntax"
)

// EngineeringAgent detects engineering defects: concurrency, memory, error handling, resources, Context.
type EngineeringAgent struct {
	llmClient *llm.Client
}

// NewEngineeringAgent creates a new engineering defect agent.
func NewEngineeringAgent(client *llm.Client) *EngineeringAgent {
	return &EngineeringAgent{llmClient: client}
}

// Name returns the agent's identifier.
func (a *EngineeringAgent) Name() string { return "engineering" }

const engineeringSystemPrompt = `You are an expert Go backend engineer specializing in code review and defect detection.
Analyze the provided Go code changes for ENGINEERING defects only.

Focus on these defect categories:
1. CONCURRENCY: data races, deadlocks, goroutine leaks, unsafe shared state, channel misuse, WaitGroup misuse
2. MEMORY: memory leaks, nil pointer dereferences, slice/map initialization, large allocations in hot paths
3. ERROR HANDLING: ignored errors, missing error propagation, panic without recovery, wrong error wrapping
4. RESOURCE MANAGEMENT: unclosed resources (files, connections, readers), missing defer, context not propagated
5. CONTEXT: context not passed to blocking calls, context deadline not respected, context value misuse
6. INTERFACE CONTRACTS: breaking changes to public APIs, wrong interface implementation, missing nil checks
7. DEPENDENCY CHANGES: import changes that affect behavior, init() side effects

For each defect, consider:
- Is this a NEW defect introduced by the change (not pre-existing)?
- What is the blast radius if this defect occurs in production?
- Are there any mitigating factors (framework-level protection, upstream locks, etc.)?

Be thorough but accurate. Prefer higher recall — report defects with confidence >= 0.30.`

// Detect runs engineering defect detection on the given change units.
func (a *EngineeringAgent) Detect(ctx context.Context, units []syntax.ChangeUnit, out *[]DefectCandidate, mu *sync.Mutex) error {
	batches := batchUnits(units, 5)

	for _, batch := range batches {
		for _, unit := range batch {
			candidates, err := a.detectUnit(ctx, unit)
			if err != nil {
				// Log but don't fail the whole pipeline
				continue
			}
			if len(candidates) > 0 {
				mu.Lock()
				*out = append(*out, candidates...)
				mu.Unlock()
			}
		}
	}
	return nil
}

func (a *EngineeringAgent) detectUnit(ctx context.Context, unit syntax.ChangeUnit) ([]DefectCandidate, error) {
	userPrompt := fmt.Sprintf(`Analyze this Go code change for engineering defects:

%s

%s`, unitContext(unit), defectPromptSuffix)

	return detectWithLLM(ctx, a.llmClient, engineeringSystemPrompt, userPrompt, unit, CategoryEngineering)
}
