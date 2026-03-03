package pipeline

import (
	"context"
	"fmt"
	"sync"
	"time"

	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"

	"github.com/go-defect-checker/internal/agent"
	"github.com/go-defect-checker/internal/config"
	"github.com/go-defect-checker/internal/diff"
	"github.com/go-defect-checker/internal/filter"
	"github.com/go-defect-checker/internal/git"
	"github.com/go-defect-checker/internal/llm"
	"github.com/go-defect-checker/internal/prd"
	"github.com/go-defect-checker/internal/report"
	"github.com/go-defect-checker/internal/syntax"
)

// Input holds all pipeline inputs.
type Input struct {
	RepoURL   string
	OldCommit string
	NewCommit string
	PRDUrl    string
}

// Pipeline orchestrates the full defect detection workflow.
type Pipeline struct {
	cfg    *config.Config
	logger *zap.Logger
}

// New creates a new pipeline.
func New(cfg *config.Config, logger *zap.Logger) *Pipeline {
	return &Pipeline{cfg: cfg, logger: logger}
}

// Run executes the full detection pipeline and returns a DefectReport.
func (p *Pipeline) Run(ctx context.Context, input Input) (report.DefectReport, error) {
	startTime := time.Now()
	p.logger.Info("starting pipeline",
		zap.String("repo", input.RepoURL),
		zap.String("old", input.OldCommit),
		zap.String("new", input.NewCommit),
	)

	// ── Stage 1: Git ──────────────────────────────────────────────────────
	gitClient := git.NewClient(input.RepoURL, p.cfg.Git.WorkDir)
	p.logger.Info("preparing repository")
	if err := gitClient.Prepare(ctx); err != nil {
		return report.DefectReport{}, fmt.Errorf("preparing repo: %w", err)
	}

	oldSHA, err := gitClient.ResolveCommit(ctx, input.OldCommit)
	if err != nil {
		return report.DefectReport{}, fmt.Errorf("resolving old commit: %w", err)
	}
	newSHA, err := gitClient.ResolveCommit(ctx, input.NewCommit)
	if err != nil {
		return report.DefectReport{}, fmt.Errorf("resolving new commit: %w", err)
	}

	// Ensure oldSHA is an ancestor of newSHA
	if !gitClient.IsAncestor(ctx, oldSHA, newSHA) {
		p.logger.Warn("old commit is not ancestor of new commit, computing merge base")
		base, err := gitClient.MergeBase(ctx, oldSHA, newSHA)
		if err != nil {
			return report.DefectReport{}, fmt.Errorf("computing merge base: %w", err)
		}
		oldSHA = base
		p.logger.Info("using merge base as old commit", zap.String("merge_base", oldSHA))
	}

	p.logger.Info("resolved commits", zap.String("old", oldSHA), zap.String("new", newSHA))

	// ── Stage 2: Diff ─────────────────────────────────────────────────────
	rawDiff, err := gitClient.DiffOutput(ctx, oldSHA, newSHA, p.cfg.Analysis.ContextLines)
	if err != nil {
		return report.DefectReport{}, fmt.Errorf("getting diff: %w", err)
	}

	fileChanges, err := diff.Parse(rawDiff)
	if err != nil {
		return report.DefectReport{}, fmt.Errorf("parsing diff: %w", err)
	}
	p.logger.Info("diff parsed", zap.Int("file_changes", len(fileChanges)))

	// ── Stage 3: Syntax Analysis ──────────────────────────────────────────
	analyzer := syntax.NewAnalyzer()
	var allUnits []syntax.ChangeUnit

	for _, fc := range fileChanges {
		if !p.cfg.Analysis.IncludeTestFiles && isTestFile(fc.NewPath) {
			continue
		}
		if isGeneratedFile(fc) {
			continue
		}

		oldSrc, newSrc, err := p.fetchFileSources(ctx, gitClient, fc, oldSHA, newSHA)
		if err != nil {
			p.logger.Warn("fetching file sources", zap.String("file", fc.NewPath), zap.Error(err))
			continue
		}

		units, err := analyzer.AnalyzeChanges(ctx, fc, oldSrc, newSrc)
		if err != nil {
			p.logger.Warn("analyzing changes", zap.String("file", fc.NewPath), zap.Error(err))
			continue
		}
		allUnits = append(allUnits, units...)
	}

	p.logger.Info("syntax analysis complete", zap.Int("change_units", len(allUnits)))

	if len(allUnits) == 0 {
		p.logger.Info("no change units found, exiting early")
		gen := report.New()
		return gen.Generate(input.RepoURL, oldSHA, newSHA, input.PRDUrl, nil, 0, startTime), nil
	}

	// ── Stage 4: PRD Feature Extraction (optional) ────────────────────────
	var prdFeatures []prd.FeatureSpec
	if input.PRDUrl != "" {
		prdFeatures, err = p.fetchPRDFeatures(ctx, input.PRDUrl)
		if err != nil {
			p.logger.Warn("PRD extraction failed (continuing without)", zap.Error(err))
		} else {
			p.logger.Info("PRD features extracted", zap.Int("count", len(prdFeatures)))
		}
	}

	// ── Stage 5: Parallel Agent Detection ────────────────────────────────
	llmClient := llm.NewClient(
		p.cfg.LLM.BaseURL,
		p.cfg.LLM.APIKey,
		p.cfg.LLM.Model,
		p.cfg.LLM.TimeoutSeconds,
		p.cfg.LLM.MaxRetries,
	)

	engAgent := agent.NewEngineeringAgent(llmClient)
	bizAgent := agent.NewBusinessAgent(llmClient)
	secAgent := agent.NewSecurityAgent(llmClient)

	var candidates []agent.DefectCandidate
	var mu sync.Mutex

	g, agentCtx := errgroup.WithContext(ctx)
	g.Go(func() error {
		p.logger.Info("engineering agent started")
		return engAgent.Detect(agentCtx, allUnits, &candidates, &mu)
	})
	g.Go(func() error {
		p.logger.Info("business agent started")
		return bizAgent.Detect(agentCtx, allUnits, prdFeatures, &candidates, &mu)
	})
	g.Go(func() error {
		p.logger.Info("security agent started")
		return secAgent.Detect(agentCtx, allUnits, &candidates, &mu)
	})

	if err := g.Wait(); err != nil {
		return report.DefectReport{}, fmt.Errorf("agent detection: %w", err)
	}

	p.logger.Info("detection complete", zap.Int("candidates", len(candidates)))

	// ── Stage 6: Validator ────────────────────────────────────────────────
	unitMap := buildUnitMap(allUnits)
	validatorAgent := agent.NewValidatorAgent(llmClient)

	validated, err := validatorAgent.Validate(ctx, candidates, unitMap)
	if err != nil {
		return report.DefectReport{}, fmt.Errorf("validation: %w", err)
	}
	p.logger.Info("validation complete", zap.Int("validated", len(validated)))

	// ── Stage 7: Filter ───────────────────────────────────────────────────
	f := filter.New(p.cfg.Filter, p.cfg.Analysis.MinConfidenceThreshold)
	filtered := f.Apply(validated)
	p.logger.Info("filtering complete", zap.Int("filtered", len(filtered)))

	// ── Stage 8: Report ───────────────────────────────────────────────────
	gen := report.New()
	r := gen.Generate(input.RepoURL, oldSHA, newSHA, input.PRDUrl, filtered, len(allUnits), startTime)

	return r, nil
}

func (p *Pipeline) fetchFileSources(ctx context.Context, gc *git.Client, fc diff.FileChange, oldSHA, newSHA string) (oldSrc, newSrc []byte, err error) {
	switch fc.ChangeType {
	case diff.ChangeTypeAdd:
		newSrc, err = gc.ShowFile(ctx, newSHA, fc.NewPath)
		return nil, newSrc, err
	case diff.ChangeTypeDelete:
		oldSrc, err = gc.ShowFile(ctx, oldSHA, fc.OldPath)
		return oldSrc, nil, err
	default:
		oldPath := fc.OldPath
		if oldPath == "" {
			oldPath = fc.NewPath
		}
		oldSrc, err = gc.ShowFile(ctx, oldSHA, oldPath)
		if err != nil {
			return nil, nil, fmt.Errorf("fetching old: %w", err)
		}
		newSrc, err = gc.ShowFile(ctx, newSHA, fc.NewPath)
		if err != nil {
			return nil, nil, fmt.Errorf("fetching new: %w", err)
		}
		return oldSrc, newSrc, nil
	}
}

func (p *Pipeline) fetchPRDFeatures(ctx context.Context, prdURL string) ([]prd.FeatureSpec, error) {
	llmClient := llm.NewClient(
		p.cfg.LLM.BaseURL,
		p.cfg.LLM.APIKey,
		p.cfg.LLM.Model,
		p.cfg.PRD.TimeoutSeconds,
		p.cfg.LLM.MaxRetries,
	)
	fetcher := prd.NewFetcher(p.cfg.PRD.TimeoutSeconds, p.cfg.PRD.MaxContentLength)
	extractor := prd.NewExtractor(llmClient)

	text, err := fetcher.Fetch(ctx, prdURL)
	if err != nil {
		return nil, err
	}
	return extractor.Extract(ctx, text)
}

func buildUnitMap(units []syntax.ChangeUnit) map[string]syntax.ChangeUnit {
	m := make(map[string]syntax.ChangeUnit, len(units))
	for _, u := range units {
		m[u.ID] = u
	}
	return m
}

func isTestFile(path string) bool {
	if path == "" {
		return false
	}
	return len(path) > 8 && path[len(path)-8:] == "_test.go"
}

func isGeneratedFile(fc diff.FileChange) bool {
	// Generated files are typically skipped (vendor/, generated markers)
	path := fc.NewPath
	if path == "" {
		path = fc.OldPath
	}
	// Basic check — full implementation would read file headers
	return len(path) > 7 && path[:7] == "vendor/"
}
