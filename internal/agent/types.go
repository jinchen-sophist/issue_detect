package agent

// Severity of a detected defect.
type Severity string

const (
	SeverityCritical Severity = "CRITICAL"
	SeverityHigh     Severity = "HIGH"
	SeverityMedium   Severity = "MEDIUM"
	SeverityLow      Severity = "LOW"
)

// Category of a detected defect.
type Category string

const (
	CategoryEngineering Category = "engineering"
	CategoryBusiness    Category = "business"
	CategorySecurity    Category = "security"
)

// UncertaintyLevel reflects the LLM's confidence stability.
type UncertaintyLevel string

const (
	UncertaintyLow    UncertaintyLevel = "LOW"
	UncertaintyMedium UncertaintyLevel = "MEDIUM"
	UncertaintyHigh   UncertaintyLevel = "HIGH"
)

// Uncertainty captures qualitative uncertainty metadata.
type Uncertainty struct {
	Level   UncertaintyLevel `json:"level"`
	Reasons []string         `json:"reasons"`
}

// DefectCandidate is the raw output from a detection agent.
type DefectCandidate struct {
	ChangeUnitID string      `json:"change_unit_id"`
	Category     Category    `json:"category"`
	Severity     Severity    `json:"severity"`
	Title        string      `json:"title"`
	Description  string      `json:"description"`
	Evidence     string      `json:"evidence"`
	Confidence   float64     `json:"confidence"` // [0,1]
	Uncertainty  Uncertainty `json:"uncertainty"`
	File         string      `json:"file"`
	LineRange    [2]int      `json:"line_range"`
	Tags         []string    `json:"tags"`
}

// ValidatedDefect is a DefectCandidate after the Validator Agent pass.
type ValidatedDefect struct {
	DefectCandidate
	ConfidenceDelta  float64  `json:"confidence_delta"`
	ValidationNotes  string   `json:"validation_notes"`
	CounterArguments []string `json:"counter_arguments"`
	TestCoverage     string   `json:"test_coverage"`
	Score            float64  `json:"score"` // composite ranking score
}

// DowngradeSeverity returns the next lower severity.
func DowngradeSeverity(s Severity) Severity {
	switch s {
	case SeverityCritical:
		return SeverityHigh
	case SeverityHigh:
		return SeverityMedium
	case SeverityMedium:
		return SeverityLow
	default:
		return SeverityLow
	}
}

// severityWeight returns the numeric weight for scoring.
func severityWeight(s Severity) float64 {
	switch s {
	case SeverityCritical:
		return 4.0
	case SeverityHigh:
		return 3.0
	case SeverityMedium:
		return 2.0
	default:
		return 1.0
	}
}

// uncertaintyPenalty returns a penalty factor [0,1].
func uncertaintyPenalty(u UncertaintyLevel) float64 {
	switch u {
	case UncertaintyHigh:
		return 0.40
	case UncertaintyMedium:
		return 0.15
	default:
		return 0.0
	}
}

// ComputeScore computes the composite ranking score.
func ComputeScore(d *ValidatedDefect) float64 {
	w := severityWeight(d.Severity)
	pen := uncertaintyPenalty(d.Uncertainty.Level)
	return w * d.Confidence * (1.0 - pen)
}
