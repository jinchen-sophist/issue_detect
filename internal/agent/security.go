package agent

import (
	"context"
	"fmt"
	"sync"

	"github.com/go-defect-checker/internal/llm"
	"github.com/go-defect-checker/internal/syntax"
)

// SecurityAgent detects security defects: injection, auth bypass, sensitive data exposure, race conditions.
type SecurityAgent struct {
	llmClient *llm.Client
}

// NewSecurityAgent creates a new security defect agent.
func NewSecurityAgent(client *llm.Client) *SecurityAgent {
	return &SecurityAgent{llmClient: client}
}

// Name returns the agent's identifier.
func (a *SecurityAgent) Name() string { return "security" }

const securitySystemPrompt = `You are an expert Go security engineer specializing in backend security vulnerabilities.
Analyze the provided Go code changes for SECURITY defects only.

Focus on these vulnerability categories:
1. INJECTION: SQL injection, command injection, LDAP injection, template injection, path traversal
2. AUTHENTICATION: missing auth checks, JWT misuse, session fixation, brute force protection
3. AUTHORIZATION: missing permission checks, IDOR (insecure direct object reference), privilege escalation
4. SENSITIVE DATA: secrets in logs, hardcoded credentials, unencrypted PII, debug info in responses
5. CRYPTOGRAPHY: weak algorithms, insecure random, wrong key management, missing TLS validation
6. RACE CONDITIONS: TOCTOU (time-of-check time-of-use), concurrent map writes, unsynchronized state
7. INPUT VALIDATION: missing size limits, integer overflow, type confusion, deserialization issues
8. DEPENDENCY: vulnerable imports, unsafe package misuse, reflection abuse

For each defect, consider:
- Is this actually exploitable in the current code context?
- What is the attack vector and potential impact (CVSS-like thinking)?
- Are there framework-level protections (ORM, middleware) that mitigate this?

Be thorough but accurate. Prefer higher recall — report defects with confidence >= 0.30.`

// Detect runs security defect detection on the given change units.
func (a *SecurityAgent) Detect(ctx context.Context, units []syntax.ChangeUnit, out *[]DefectCandidate, mu *sync.Mutex) error {
	for _, unit := range units {
		candidates, err := a.detectUnit(ctx, unit)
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

func (a *SecurityAgent) detectUnit(ctx context.Context, unit syntax.ChangeUnit) ([]DefectCandidate, error) {
	userPrompt := fmt.Sprintf(`Analyze this Go code change for security vulnerabilities:

%s

%s`, unitContext(unit), defectPromptSuffix)

	return detectWithLLM(ctx, a.llmClient, securitySystemPrompt, userPrompt, unit, CategorySecurity)
}
