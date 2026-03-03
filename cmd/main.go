package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
	"go.uber.org/zap"

	"github.com/go-defect-checker/internal/config"
	"github.com/go-defect-checker/internal/pipeline"
	"github.com/go-defect-checker/internal/report"
)

var (
	cfgFile    string
	repoURL    string
	oldCommit  string
	newCommit  string
	prdURL     string
	outputFile string
	verbose    bool
)

func main() {
	root := &cobra.Command{
		Use:   "go-defect-checker",
		Short: "Go backend change defect detection tool",
		Long: `go-defect-checker analyzes Go code changes between two commits
and detects engineering, business logic, and security defects using
Tree-sitter AST analysis and LLM-powered multi-agent detection.`,
	}

	detect := &cobra.Command{
		Use:   "detect",
		Short: "Detect defects in a Go repository commit range",
		Example: `  go-defect-checker detect \
    --repo git@github.com:org/repo.git \
    --old a1b2c3d \
    --new e4f5g6h \
    --prd-url https://doc.example.com/prd \
    --output report.json`,
		RunE: runDetect,
	}

	detect.Flags().StringVar(&repoURL, "repo", "", "Git repository URL (SSH or HTTPS) [required]")
	detect.Flags().StringVar(&oldCommit, "old", "", "Old commit/branch/tag (base) [required]")
	detect.Flags().StringVar(&newCommit, "new", "", "New commit/branch/tag (head) [required]")
	detect.Flags().StringVar(&prdURL, "prd-url", "", "Optional PRD URL for business logic context")
	detect.Flags().StringVarP(&outputFile, "output", "o", "", "Output file path (default: stdout)")
	detect.Flags().BoolVarP(&verbose, "verbose", "v", false, "Enable verbose logging")
	_ = detect.MarkFlagRequired("repo")
	_ = detect.MarkFlagRequired("old")
	_ = detect.MarkFlagRequired("new")

	root.PersistentFlags().StringVar(&cfgFile, "config", "", "Config file (default: ./config.yaml)")
	root.AddCommand(detect)

	if err := root.Execute(); err != nil {
		os.Exit(1)
	}
}

func runDetect(cmd *cobra.Command, args []string) error {
	// Load config
	cfg, err := config.Load(cfgFile)
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}
	if verbose {
		cfg.Output.Verbose = true
	}

	// Build logger
	var logger *zap.Logger
	if cfg.Output.Verbose {
		logger, err = zap.NewDevelopment()
	} else {
		logger, err = zap.NewProduction()
	}
	if err != nil {
		return fmt.Errorf("creating logger: %w", err)
	}
	defer logger.Sync() //nolint:errcheck

	// Validate LLM key
	if cfg.LLM.APIKey == "" {
		logger.Warn("GDC_LLM_API_KEY not set; LLM calls may fail")
	}

	// Set up context with signal handling
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	// Run pipeline
	p := pipeline.New(cfg, logger)
	result, err := p.Run(ctx, pipeline.Input{
		RepoURL:   repoURL,
		OldCommit: oldCommit,
		NewCommit: newCommit,
		PRDUrl:    prdURL,
	})
	if err != nil {
		return fmt.Errorf("pipeline failed: %w", err)
	}

	// Output report
	gen := report.New()

	if outputFile != "" {
		if err := gen.SaveToFile(outputFile, result, cfg.Output.Format); err != nil {
			return fmt.Errorf("saving report: %w", err)
		}
		fmt.Fprintf(os.Stderr, "Report saved to: %s\n", outputFile)
	}

	// Always print text summary to stdout
	gen.WriteText(os.Stdout, result)

	// Print JSON to stdout if no file output and format is json
	if outputFile == "" && cfg.Output.Format == "json" {
		if err := gen.WriteJSON(os.Stdout, result); err != nil {
			return fmt.Errorf("writing JSON: %w", err)
		}
	}

	// Exit with non-zero code if critical/high defects found
	for _, d := range result.Defects {
		if d.Severity == "CRITICAL" || d.Severity == "HIGH" {
			os.Exit(2)
		}
	}

	return nil
}
