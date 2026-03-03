package prd

import (
	"context"
	"fmt"

	"github.com/go-defect-checker/internal/llm"
)

// FeatureSpec represents a single extracted product feature or requirement.
type FeatureSpec struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Rules       []string `json:"rules"`
	Constraints []string `json:"constraints"`
}

// Extractor uses LLM to extract structured feature specs from PRD text.
type Extractor struct {
	llmClient *llm.Client
}

// NewExtractor creates a new PRD extractor.
func NewExtractor(llmClient *llm.Client) *Extractor {
	return &Extractor{llmClient: llmClient}
}

// Extract sends PRD text to the LLM and returns structured feature specs.
func (e *Extractor) Extract(ctx context.Context, prdText string) ([]FeatureSpec, error) {
	systemPrompt := `You are a product requirements analyst. Extract structured feature specifications from the provided PRD document.
Return a JSON array of feature specs with this exact structure:
[
  {
    "id": "F001",
    "title": "Feature name",
    "description": "What this feature does",
    "rules": ["Business rule 1", "Business rule 2"],
    "constraints": ["Constraint 1", "Constraint 2"]
  }
]

Focus on:
- Functional requirements and business rules
- Input/output constraints and boundary conditions
- Idempotency and consistency requirements
- Permission and access control rules
- Error handling expectations

Return ONLY valid JSON, no markdown, no explanation.`

	userMsg := fmt.Sprintf("Extract feature specifications from this PRD:\n\n%s", prdText)

	messages := []llm.Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userMsg},
	}

	var features []FeatureSpec
	if err := e.llmClient.ChatJSON(ctx, messages, &features); err != nil {
		return nil, fmt.Errorf("extracting PRD features: %w", err)
	}

	// Ensure IDs are set
	for i := range features {
		if features[i].ID == "" {
			features[i].ID = fmt.Sprintf("F%03d", i+1)
		}
	}

	return features, nil
}
