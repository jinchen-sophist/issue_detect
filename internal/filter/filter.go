package filter

import (
	"sort"

	"github.com/go-defect-checker/internal/agent"
	"github.com/go-defect-checker/internal/config"
)

// Filter applies deduplication, confidence×uncertainty matrix, and quota controls.
type Filter struct {
	cfg           config.FilterConfig
	minConfidence float64
}

// New creates a new Filter.
func New(cfg config.FilterConfig, minConfidence float64) *Filter {
	return &Filter{cfg: cfg, minConfidence: minConfidence}
}

// Apply filters and sorts validated defects according to the configured rules.
func (f *Filter) Apply(defects []agent.ValidatedDefect) []agent.ValidatedDefect {
	// Step 1: Deduplicate
	defects = f.deduplicate(defects)

	// Step 2: Apply confidence × uncertainty matrix
	defects = f.applyMatrix(defects)

	// Step 3: Apply minimum confidence threshold
	defects = f.applyMinThreshold(defects, f.minConfidence)

	// Step 4: Sort by composite score descending
	sort.Slice(defects, func(i, j int) bool {
		if defects[i].Severity != defects[j].Severity {
			return severityOrder(defects[i].Severity) > severityOrder(defects[j].Severity)
		}
		return defects[i].Score > defects[j].Score
	})

	// Step 5: Apply quotas
	defects = f.applyQuotas(defects)

	return defects
}

// deduplicate removes duplicate defects based on (ChangeUnitID, Title) similarity.
func (f *Filter) deduplicate(defects []agent.ValidatedDefect) []agent.ValidatedDefect {
	seen := map[string]bool{}
	var result []agent.ValidatedDefect
	for _, d := range defects {
		key := d.ChangeUnitID + "|" + d.Title
		if !seen[key] {
			seen[key] = true
			result = append(result, d)
		}
	}
	return result
}

// applyMatrix applies the confidence × uncertainty decision matrix.
func (f *Filter) applyMatrix(defects []agent.ValidatedDefect) []agent.ValidatedDefect {
	var result []agent.ValidatedDefect
	for _, d := range defects {
		action, _ := applyMatrixRule(d.Confidence, d.Uncertainty.Level)
		switch action {
		case actionKeep:
			result = append(result, d)
		case actionDowngrade:
			d.Severity = agent.DowngradeSeverity(d.Severity)
			d.Score = agent.ComputeScore(&d)
			result = append(result, d)
		case actionDiscard:
			// drop
		}
	}
	return result
}

type action int

const (
	actionKeep      action = iota
	actionDowngrade action = iota
	actionDiscard   action = iota
)

func applyMatrixRule(confidence float64, uncertainty agent.UncertaintyLevel) (action, agent.Severity) {
	switch {
	case confidence >= 0.8:
		if uncertainty == agent.UncertaintyLow {
			return actionKeep, ""
		}
		return actionDowngrade, ""

	case confidence >= 0.55:
		if uncertainty == agent.UncertaintyHigh {
			return actionDiscard, ""
		}
		return actionKeep, ""

	case confidence >= 0.30:
		if uncertainty == agent.UncertaintyLow {
			return actionKeep, ""
		}
		return actionDiscard, ""

	default:
		return actionDiscard, ""
	}
}

func (f *Filter) applyMinThreshold(defects []agent.ValidatedDefect, min float64) []agent.ValidatedDefect {
	var result []agent.ValidatedDefect
	for _, d := range defects {
		if d.Confidence >= min {
			result = append(result, d)
		}
	}
	return result
}

// applyQuotas enforces:
// - CRITICAL: unlimited
// - HIGH per category: <= 10
// - MEDIUM total: <= 15
// - per ChangeUnit: <= 3
func (f *Filter) applyQuotas(defects []agent.ValidatedDefect) []agent.ValidatedDefect {
	quota := f.cfg.Quota
	highPerCat := map[agent.Category]int{}
	mediumTotal := 0
	perUnit := map[string]int{}

	var result []agent.ValidatedDefect
	for _, d := range defects {
		// Per-unit quota
		if perUnit[d.ChangeUnitID] >= quota.MaxPerChangeUnit {
			continue
		}

		switch d.Severity {
		case agent.SeverityCritical:
			// unlimited
		case agent.SeverityHigh:
			if quota.HighMaxPerCategory > 0 && highPerCat[d.Category] >= quota.HighMaxPerCategory {
				continue
			}
			highPerCat[d.Category]++
		case agent.SeverityMedium:
			if quota.MediumTotalMax > 0 && mediumTotal >= quota.MediumTotalMax {
				continue
			}
			mediumTotal++
		case agent.SeverityLow:
			// apply same medium budget for low
			if quota.MediumTotalMax > 0 && mediumTotal >= quota.MediumTotalMax {
				continue
			}
			mediumTotal++
		}

		perUnit[d.ChangeUnitID]++
		result = append(result, d)
	}
	return result
}

func severityOrder(s agent.Severity) int {
	switch s {
	case agent.SeverityCritical:
		return 4
	case agent.SeverityHigh:
		return 3
	case agent.SeverityMedium:
		return 2
	default:
		return 1
	}
}
