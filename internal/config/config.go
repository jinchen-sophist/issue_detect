package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/viper"
)

type Config struct {
	LLM      LLMConfig      `mapstructure:"llm"`
	Git      GitConfig      `mapstructure:"git"`
	Analysis AnalysisConfig `mapstructure:"analysis"`
	Filter   FilterConfig   `mapstructure:"filter"`
	PRD      PRDConfig      `mapstructure:"prd"`
	Output   OutputConfig   `mapstructure:"output"`
}

type LLMConfig struct {
	BaseURL        string `mapstructure:"base_url"`
	APIKey         string `mapstructure:"api_key"`
	Model          string `mapstructure:"model"`
	TimeoutSeconds int    `mapstructure:"timeout_seconds"`
	MaxRetries     int    `mapstructure:"max_retries"`
}

type GitConfig struct {
	WorkDir    string `mapstructure:"work_dir"`
	FetchDepth int    `mapstructure:"fetch_depth"`
}

type AnalysisConfig struct {
	MinConfidenceThreshold float64 `mapstructure:"min_confidence_threshold"`
	IncludeTestFiles       bool    `mapstructure:"include_test_files"`
	ContextLines           int     `mapstructure:"context_lines"`
}

type FilterConfig struct {
	Quota QuotaConfig `mapstructure:"quota"`
}

type QuotaConfig struct {
	CriticalMax        int `mapstructure:"critical_max"`
	HighMaxPerCategory int `mapstructure:"high_max_per_category"`
	MediumTotalMax     int `mapstructure:"medium_total_max"`
	MaxPerChangeUnit   int `mapstructure:"max_per_change_unit"`
}

type PRDConfig struct {
	TimeoutSeconds   int `mapstructure:"timeout_seconds"`
	MaxContentLength int `mapstructure:"max_content_length"`
}

type OutputConfig struct {
	Format  string `mapstructure:"format"`
	Verbose bool   `mapstructure:"verbose"`
}

func Load(cfgFile string) (*Config, error) {
	v := viper.New()

	// Defaults
	v.SetDefault("llm.base_url", "https://api.openai.com/v1")
	v.SetDefault("llm.model", "gpt-4o")
	v.SetDefault("llm.timeout_seconds", 60)
	v.SetDefault("llm.max_retries", 3)
	v.SetDefault("git.work_dir", "/tmp/gdc-repos")
	v.SetDefault("git.fetch_depth", 0)
	v.SetDefault("analysis.min_confidence_threshold", 0.30)
	v.SetDefault("analysis.include_test_files", false)
	v.SetDefault("analysis.context_lines", 10)
	v.SetDefault("filter.quota.critical_max", -1)
	v.SetDefault("filter.quota.high_max_per_category", 10)
	v.SetDefault("filter.quota.medium_total_max", 15)
	v.SetDefault("filter.quota.max_per_change_unit", 3)
	v.SetDefault("prd.timeout_seconds", 30)
	v.SetDefault("prd.max_content_length", 50000)
	v.SetDefault("output.format", "json")
	v.SetDefault("output.verbose", false)

	if cfgFile != "" {
		v.SetConfigFile(cfgFile)
	} else {
		v.SetConfigName("config")
		v.SetConfigType("yaml")
		v.AddConfigPath(".")
		v.AddConfigPath("$HOME/.gdc")
	}

	// Environment variable overrides
	v.SetEnvPrefix("GDC")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	if err := v.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			return nil, fmt.Errorf("reading config: %w", err)
		}
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("unmarshaling config: %w", err)
	}

	// Override from explicit env vars
	if key := os.Getenv("GDC_LLM_API_KEY"); key != "" {
		cfg.LLM.APIKey = key
	}
	if url := os.Getenv("GDC_LLM_BASE_URL"); url != "" {
		cfg.LLM.BaseURL = url
	}
	if model := os.Getenv("GDC_LLM_MODEL"); model != "" {
		cfg.LLM.Model = model
	}

	return &cfg, nil
}
