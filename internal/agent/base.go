package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/go-defect-checker/internal/llm"
	"github.com/go-defect-checker/internal/syntax"
)

// Agent is the common interface for all detection agents.
type Agent interface {
	Name() string
}

// llmDefectResponse is the expected JSON structure from detection prompts.
type llmDefectResponse struct {
	Defects []struct {
		Title       string  `json:"title"`
		Description string  `json:"description"`
		Evidence    string  `json:"evidence"`
		Severity    string  `json:"severity"`
		Confidence  float64 `json:"confidence"`
		Uncertainty struct {
			Level   string   `json:"level"`
			Reasons []string `json:"reasons"`
		} `json:"uncertainty"`
		Tags []string `json:"tags"`
	} `json:"defects"`
}

// parseDefectsFromLLM parses LLM JSON output into DefectCandidate slice.
func parseDefectsFromLLM(raw string, unit syntax.ChangeUnit, category Category) ([]DefectCandidate, error) {
	raw = strings.TrimSpace(raw)
	// Strip markdown fences
	for _, fence := range []string{"```json", "```"} {
		if idx := strings.Index(raw, fence); idx >= 0 {
			raw = raw[idx+len(fence):]
			if end := strings.Index(raw, "```"); end >= 0 {
				raw = raw[:end]
			}
			raw = strings.TrimSpace(raw)
			break
		}
	}

	var resp llmDefectResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		// Try wrapping in object
		wrapped := fmt.Sprintf(`{"defects": %s}`, raw)
		if err2 := json.Unmarshal([]byte(wrapped), &resp); err2 != nil {
			return nil, fmt.Errorf("parsing defect JSON: %w (raw: %.300s)", err, raw)
		}
	}

	var candidates []DefectCandidate
	for _, d := range resp.Defects {
		sev := parseSeverity(d.Severity)
		unc := Uncertainty{
			Level:   parseUncertainty(d.Uncertainty.Level),
			Reasons: d.Uncertainty.Reasons,
		}
		if unc.Reasons == nil {
			unc.Reasons = []string{}
		}

		conf := d.Confidence
		if conf <= 0 {
			conf = 0.5 // safe default
		}

		candidate := DefectCandidate{
			ChangeUnitID: unit.ID,
			Category:     category,
			Severity:     sev,
			Title:        d.Title,
			Description:  d.Description,
			Evidence:     d.Evidence,
			Confidence:   conf,
			Uncertainty:  unc,
			File:         unit.File,
			LineRange:    unit.LineRange,
			Tags:         d.Tags,
		}
		if candidate.Tags == nil {
			candidate.Tags = []string{}
		}
		candidates = append(candidates, candidate)
	}
	return candidates, nil
}

func parseSeverity(s string) Severity {
	switch strings.ToUpper(s) {
	case "CRITICAL":
		return SeverityCritical
	case "HIGH":
		return SeverityHigh
	case "MEDIUM":
		return SeverityMedium
	default:
		return SeverityLow
	}
}

func parseUncertainty(s string) UncertaintyLevel {
	switch strings.ToUpper(s) {
	case "HIGH":
		return UncertaintyHigh
	case "MEDIUM":
		return UncertaintyMedium
	default:
		return UncertaintyLow
	}
}

// batchUnits groups change units into batches to avoid oversized prompts.
func batchUnits(units []syntax.ChangeUnit, maxBatchSize int) [][]syntax.ChangeUnit {
	var batches [][]syntax.ChangeUnit
	for i := 0; i < len(units); i += maxBatchSize {
		end := i + maxBatchSize
		if end > len(units) {
			end = len(units)
		}
		batches = append(batches, units[i:end])
	}
	return batches
}

// unitContext formats a ChangeUnit for LLM prompts.
func unitContext(unit syntax.ChangeUnit) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "ID: %s\nKind: %s\nChange: %s\nFile: %s\nLines: %d-%d\n",
		unit.ID, unit.Kind, unit.ChangeType, unit.File, unit.LineRange[0], unit.LineRange[1])
	if unit.OldCode != "" {
		fmt.Fprintf(&sb, "\n--- OLD CODE ---\n%s\n", unit.OldCode)
	}
	if unit.NewCode != "" {
		fmt.Fprintf(&sb, "\n+++ NEW CODE +++\n%s\n", unit.NewCode)
	}
	if len(unit.Callees) > 0 {
		fmt.Fprintf(&sb, "\nCallees: %s\n", strings.Join(unit.Callees, ", "))
	}
	return sb.String()
}

// defectPromptSuffix is the common JSON format instruction.
const defectPromptSuffix = `
Return ONLY valid JSON in this exact format:
{
  "defects": [
    {
      "title": "Short defect title",
      "description": "Detailed description of the defect and its impact",
      "evidence": "Specific code evidence or line reference",
      "severity": "CRITICAL|HIGH|MEDIUM|LOW",
      "confidence": 0.75,
      "uncertainty": {
        "level": "LOW|MEDIUM|HIGH",
        "reasons": ["reason if uncertain"]
      },
      "tags": ["tag1", "tag2"]
    }
  ]
}

If no defects are found, return: {"defects": []}
confidence must be a float between 0.0 and 1.0.
Only report defects with confidence >= 0.30.`

// detectWithLLM is a helper that sends a prompt and parses the response.
func detectWithLLM(ctx context.Context, client *llm.Client, systemPrompt, userPrompt string, unit syntax.ChangeUnit, category Category) ([]DefectCandidate, error) {
	messages := []llm.Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userPrompt},
	}

	raw, err := client.Chat(ctx, messages)
	if err != nil {
		return nil, err
	}

	return parseDefectsFromLLM(raw, unit, category)
}
