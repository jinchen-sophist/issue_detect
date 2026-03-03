package report

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/go-defect-checker/internal/agent"
)

// DefectReport is the final output structure.
type DefectReport struct {
	GeneratedAt time.Time               `json:"generated_at"`
	Repository  string                  `json:"repository"`
	OldCommit   string                  `json:"old_commit"`
	NewCommit   string                  `json:"new_commit"`
	PRDUrl      string                  `json:"prd_url,omitempty"`
	Summary     Summary                 `json:"summary"`
	Defects     []agent.ValidatedDefect `json:"defects"`
	ChangeUnits int                     `json:"change_units_analyzed"`
	Duration    string                  `json:"duration"`
}

// Summary provides aggregate statistics.
type Summary struct {
	Total      int            `json:"total"`
	BySeverity map[string]int `json:"by_severity"`
	ByCategory map[string]int `json:"by_category"`
}

// Generator builds DefectReports.
type Generator struct{}

// New creates a new report generator.
func New() *Generator {
	return &Generator{}
}

// Generate builds a DefectReport from validated defects.
func (g *Generator) Generate(
	repo, oldCommit, newCommit, prdURL string,
	defects []agent.ValidatedDefect,
	changeUnits int,
	startTime time.Time,
) DefectReport {
	summary := Summary{
		Total:      len(defects),
		BySeverity: map[string]int{},
		ByCategory: map[string]int{},
	}
	for _, d := range defects {
		summary.BySeverity[string(d.Severity)]++
		summary.ByCategory[string(d.Category)]++
	}

	return DefectReport{
		GeneratedAt: time.Now().UTC(),
		Repository:  repo,
		OldCommit:   oldCommit,
		NewCommit:   newCommit,
		PRDUrl:      prdURL,
		Summary:     summary,
		Defects:     defects,
		ChangeUnits: changeUnits,
		Duration:    time.Since(startTime).Round(time.Millisecond).String(),
	}
}

// WriteJSON serializes the report to the given writer as JSON.
func (g *Generator) WriteJSON(w io.Writer, r DefectReport) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

// WriteText outputs a human-readable text report.
func (g *Generator) WriteText(w io.Writer, r DefectReport) {
	fmt.Fprintf(w, "╔══════════════════════════════════════════════════════════╗\n")
	fmt.Fprintf(w, "║         Go Defect Detection Report                       ║\n")
	fmt.Fprintf(w, "╚══════════════════════════════════════════════════════════╝\n\n")

	fmt.Fprintf(w, "Repository : %s\n", r.Repository)
	fmt.Fprintf(w, "Commits    : %s → %s\n", r.OldCommit[:min(8, len(r.OldCommit))], r.NewCommit[:min(8, len(r.NewCommit))])
	if r.PRDUrl != "" {
		fmt.Fprintf(w, "PRD        : %s\n", r.PRDUrl)
	}
	fmt.Fprintf(w, "Generated  : %s\n", r.GeneratedAt.Format(time.RFC3339))
	fmt.Fprintf(w, "Duration   : %s\n", r.Duration)
	fmt.Fprintf(w, "Units      : %d change units analyzed\n\n", r.ChangeUnits)

	fmt.Fprintf(w, "─── Summary ──────────────────────────────────────────────\n")
	fmt.Fprintf(w, "Total defects : %d\n", r.Summary.Total)
	for sev, cnt := range r.Summary.BySeverity {
		fmt.Fprintf(w, "  %-10s: %d\n", sev, cnt)
	}
	fmt.Fprintf(w, "\n")

	if len(r.Defects) == 0 {
		fmt.Fprintf(w, "No defects found.\n")
		return
	}

	fmt.Fprintf(w, "─── Defects ──────────────────────────────────────────────\n\n")
	for i, d := range r.Defects {
		severityIcon := severityIcon(d.Severity)
		fmt.Fprintf(w, "%s [%d] %s [%s/%s] confidence=%.2f\n",
			severityIcon, i+1, d.Title, d.Category, d.Severity, d.Confidence)
		fmt.Fprintf(w, "    File  : %s:%d-%d\n", d.File, d.LineRange[0], d.LineRange[1])
		fmt.Fprintf(w, "    Unit  : %s\n", d.ChangeUnitID)
		fmt.Fprintf(w, "    Desc  : %s\n", wordWrap(d.Description, 70, "            "))
		if d.Evidence != "" {
			fmt.Fprintf(w, "    Evid  : %s\n", wordWrap(d.Evidence, 70, "            "))
		}
		if len(d.CounterArguments) > 0 {
			fmt.Fprintf(w, "    Counter: %s\n", d.CounterArguments[0])
		}
		fmt.Fprintf(w, "\n")
	}
}

// SaveToFile writes the report to a file path.
func (g *Generator) SaveToFile(path string, r DefectReport, format string) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("creating output file: %w", err)
	}
	defer f.Close()

	if format == "json" {
		return g.WriteJSON(f, r)
	}
	g.WriteText(f, r)
	return nil
}

func severityIcon(s agent.Severity) string {
	switch s {
	case agent.SeverityCritical:
		return "🔴"
	case agent.SeverityHigh:
		return "🟠"
	case agent.SeverityMedium:
		return "🟡"
	default:
		return "🔵"
	}
}

func wordWrap(s string, width int, indent string) string {
	if len(s) <= width {
		return s
	}
	var lines []string
	for len(s) > width {
		i := strings.LastIndex(s[:width], " ")
		if i < 0 {
			i = width
		}
		lines = append(lines, s[:i])
		s = s[i+1:]
	}
	lines = append(lines, s)
	return strings.Join(lines, "\n"+indent)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
