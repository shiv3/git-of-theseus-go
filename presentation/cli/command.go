package cli

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/git-of-theseus-go/domain/entity"
	"github.com/git-of-theseus-go/domain/repository"
	"github.com/git-of-theseus-go/infrastructure/filesystem"
	gitrepo "github.com/git-of-theseus-go/infrastructure/git"
	"github.com/git-of-theseus-go/usecase"
	"github.com/spf13/cobra"
)

type Config struct {
	Branch     string
	Only       string
	Ignore     string
	Quiet      bool
	MaxCommits int
	Interval   string // Changed to string for human-readable intervals
	Since      string // Start date for analysis
	Until      string // End date for analysis
	NumProcs   int
	RepoPath   string
}

func NewRootCommand() *cobra.Command {
	var config Config

	rootCmd := &cobra.Command{
		Use:   "git-of-theseus-go [repo-path]",
		Short: "Analyze Git repository evolution over time",
		Long:  `git-of-theseus-go is a tool for analyzing how a Git repository has evolved over time.`,
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				config.RepoPath = args[0]
			} else {
				config.RepoPath = "."
			}

			return runAnalysis(config)
		},
	}

	// Add flags
	rootCmd.Flags().StringVarP(&config.Branch, "branch", "b", "", "Branch to analyze")
	rootCmd.Flags().StringVar(&config.Only, "only", "", "Only analyze files matching pattern (comma-separated)")
	rootCmd.Flags().StringVar(&config.Ignore, "ignore", "", "Ignore files matching pattern (comma-separated)")
	rootCmd.Flags().BoolVarP(&config.Quiet, "quiet", "q", false, "Suppress progress output")
	rootCmd.Flags().IntVar(&config.MaxCommits, "max-commits", 0, "Maximum number of commits to analyze")
	rootCmd.Flags().StringVar(&config.Interval, "interval", "", "Min difference between commits to analyze (e.g., '7d', '1w', '1m', '1y', or seconds. default: 7d)")
	rootCmd.Flags().StringVar(&config.Since, "since", "", "Analyze commits since this date (YYYY-MM-DD)")
	rootCmd.Flags().StringVar(&config.Until, "until", "", "Analyze commits until this date (YYYY-MM-DD)")
	rootCmd.Flags().IntVar(&config.NumProcs, "procs", 1, "Number of parallel processes")

	return rootCmd
}

func runAnalysis(config Config) error {
	// Initialize repositories - use optimized version for better performance
	baseGitRepo := gitrepo.NewOptimizedGitRepository()
	if err := baseGitRepo.Open(config.RepoPath); err != nil {
		return fmt.Errorf("failed to open repository: %w", err)
	}
	defer baseGitRepo.Close()

	// Wrap with caching
	gitRepo := gitrepo.NewCachedGitRepository(baseGitRepo)

	fileRepo := filesystem.NewFileRepository()

	// Setup progress reporter
	progress := NewProgressReporter(config.Quiet)

	// Parse patterns
	var onlyPatterns []string
	if config.Only != "" {
		onlyPatterns = strings.Split(config.Only, ",")
	}

	var ignorePatterns []string
	if config.Ignore != "" {
		ignorePatterns = strings.Split(config.Ignore, ",")
	}

	// Parse interval to seconds
	intervalSeconds, err := usecase.ParseInterval(config.Interval)
	if err != nil {
		return fmt.Errorf("invalid interval: %w", err)
	}

	// Parse date filters
	var sinceTime, untilTime *time.Time
	if config.Since != "" {
		t, err := time.Parse("2006-01-02", config.Since)
		if err != nil {
			return fmt.Errorf("invalid since date (use YYYY-MM-DD format): %w", err)
		}
		sinceTime = &t
	}
	if config.Until != "" {
		t, err := time.Parse("2006-01-02", config.Until)
		if err != nil {
			return fmt.Errorf("invalid until date (use YYYY-MM-DD format): %w", err)
		}
		untilTime = &t
	}

	// Create analyzer
	analyzerConfig := usecase.AnalyzerConfig{
		Branch:         config.Branch,
		OnlyPatterns:   onlyPatterns,
		IgnorePatterns: ignorePatterns,
		Quiet:          config.Quiet,
		MaxCommits:     config.MaxCommits,
		Interval:       intervalSeconds,
		Since:          sinceTime,
		Until:          untilTime,
		NumProcs:       config.NumProcs,
	}

	baseAnalyzer := usecase.NewAnalyzer(gitRepo, fileRepo, analyzerConfig, progress)

	// Use parallel analyzer for better performance
	parallelAnalyzer := usecase.NewParallelAnalyzer(baseAnalyzer, config.NumProcs)

	// Use incremental analyzer for even better performance
	analyzer := usecase.NewIncrementalAnalyzer(parallelAnalyzer)

	// Run analysis
	result, err := analyzer.Analyze()
	if err != nil {
		return fmt.Errorf("analysis failed: %w", err)
	}

	// Write output files
	if !config.Quiet {
		fmt.Fprintln(os.Stderr, "Writing output files...")
	}

	if err := writeResults(fileRepo, result); err != nil {
		return fmt.Errorf("failed to write results: %w", err)
	}

	return nil
}

func writeResults(fileRepo repository.FileRepository, result *entity.AnalysisResult) error {
	files := map[string]interface{}{
		"cohorts.json":  result.Cohorts,
		"authors.json":  result.Authors,
		"exts.json":     result.Exts,
		"dirs.json":     result.Dirs,
		"domains.json":  result.Domains,
		"survival.json": result.Survival,
	}

	for filename, data := range files {
		fmt.Fprintf(os.Stderr, "Writing %s data to %s\n", strings.TrimSuffix(filename, ".json"), filename)
		if err := fileRepo.WriteJSON(filename, data); err != nil {
			return fmt.Errorf("failed to write %s: %w", filename, err)
		}
	}

	return nil
}
