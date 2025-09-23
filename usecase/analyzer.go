package usecase

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/git-of-theseus-go/domain/entity"
	"github.com/git-of-theseus-go/domain/repository"
)

type AnalyzerConfig struct {
	Branch         string
	OnlyPatterns   []string
	IgnorePatterns []string
	Quiet          bool
	MaxCommits     int
	Interval       int
	Since          *time.Time // Start date for analysis
	Until          *time.Time // End date for analysis
	NumProcs       int
}

type Analyzer struct {
	gitRepo  repository.GitRepository
	fileRepo repository.FileRepository
	config   AnalyzerConfig
	progress ProgressReporter
}

type ProgressReporter interface {
	StartPhase(phase string, total int)
	UpdateProgress(current int)
	EndPhase()
}

func NewAnalyzer(
	gitRepo repository.GitRepository,
	fileRepo repository.FileRepository,
	config AnalyzerConfig,
	progress ProgressReporter,
) *Analyzer {
	return &Analyzer{
		gitRepo:  gitRepo,
		fileRepo: fileRepo,
		config:   config,
		progress: progress,
	}
}

func (a *Analyzer) Analyze() (*entity.AnalysisResult, error) {
	// Get and sample commits in one step (like Python version)
	a.progress.StartPhase("Sampling commits", -1)
	sampledCommits, err := a.getAndSampleCommits()
	if err != nil {
		return nil, fmt.Errorf("failed to get commits: %w", err)
	}
	a.progress.EndPhase()

	// Discover entries
	a.progress.StartPhase("Discovering entries", len(sampledCommits))
	entries, err := a.discoverEntries(sampledCommits)
	if err != nil {
		return nil, fmt.Errorf("failed to discover entries: %w", err)
	}
	a.progress.EndPhase()

	// Analyze commit history
	a.progress.StartPhase("Analyzing commit history", a.countTotalEntries(entries))
	histograms, err := a.analyzeHistory(sampledCommits, entries)
	if err != nil {
		return nil, fmt.Errorf("failed to analyze history: %w", err)
	}
	a.progress.EndPhase()

	// Aggregate results
	result := a.aggregateResults(sampledCommits, histograms)

	return result, nil
}

func (a *Analyzer) getAndSampleCommits() ([]*entity.Commit, error) {
	// Get the starting commit (HEAD or specified branch)
	var headCommit *entity.Commit
	var err error

	if a.config.Branch != "" {
		headCommit, err = a.gitRepo.GetBranchHead(a.config.Branch)
	} else {
		headCommit, err = a.gitRepo.GetHead()
	}

	if err != nil {
		return nil, fmt.Errorf("failed to get head commit: %w", err)
	}

	// Backtrack and sample commits in one pass (like Python version)
	sampled := make([]*entity.Commit, 0)
	current := headCommit

	// Calculate interval in seconds
	intervalSeconds := a.config.Interval
	if intervalSeconds <= 0 {
		intervalSeconds = 7 * 24 * 60 * 60 // Default 7 days
	}

	var lastTimestamp *time.Time
	commitCount := 0

	for current != nil {
		commitCount++

		// Apply date filters
		includeCommit := true
		if a.config.Since != nil && current.Timestamp.Before(*a.config.Since) {
			includeCommit = false
			// Stop if we've gone before the since date
			break
		}
		if a.config.Until != nil && current.Timestamp.After(*a.config.Until) {
			includeCommit = false
		}

		// Sample based on time interval (like Python version)
		if includeCommit {
			if lastTimestamp == nil || current.Timestamp.Before(lastTimestamp.Add(-time.Duration(intervalSeconds)*time.Second)) {
				sampled = append(sampled, current)
				lastTimestamp = &current.Timestamp

				// Apply max commits limit if set
				if a.config.MaxCommits > 0 && len(sampled) >= a.config.MaxCommits {
					break
				}
			}
		}

		// Progress update every 100 commits
		if commitCount%100 == 0 {
			a.progress.UpdateProgress(len(sampled))
		}

		// Get parent commit
		if len(current.ParentIDs) > 0 {
			parent, err := a.gitRepo.GetCommit(current.ParentIDs[0])
			if err != nil {
				// If we can't get parent, we've reached the end
				break
			}
			current = parent
		} else {
			// No more parents
			break
		}
	}

	// Reverse to get chronological order (oldest to newest)
	for i, j := 0, len(sampled)-1; i < j; i, j = i+1, j-1 {
		sampled[i], sampled[j] = sampled[j], sampled[i]
	}

	return sampled, nil
}

func (a *Analyzer) sampleCommits(commits []*entity.Commit) []*entity.Commit {
	// If MaxCommits is set, use that
	if a.config.MaxCommits > 0 && len(commits) > a.config.MaxCommits {
		sampled := make([]*entity.Commit, 0, a.config.MaxCommits)
		interval := float64(len(commits)) / float64(a.config.MaxCommits)

		for i := 0; i < a.config.MaxCommits; i++ {
			index := int(float64(i) * interval)
			if index < len(commits) {
				sampled = append(sampled, commits[index])
			}
		}
		return sampled
	}

	// If no commits, return empty
	if len(commits) == 0 {
		return commits
	}

	// Default: Use time-based sampling like Python version
	// Python default is 7 days = 604800 seconds
	intervalSeconds := a.config.Interval
	if intervalSeconds <= 0 {
		intervalSeconds = 7 * 24 * 60 * 60 // 7 days in seconds
	}

	sampled := make([]*entity.Commit, 0)
	var lastTimestamp *int64

	// Sample commits based on time interval
	// Commits are now in chronological order (oldest to newest)
	for _, commit := range commits {
		commitTime := commit.Timestamp.Unix()

		// Sample if this is the first commit or if enough time has passed since last sample
		if lastTimestamp == nil || commitTime >= *lastTimestamp+int64(intervalSeconds) {
			sampled = append(sampled, commit)
			lastTimestamp = &commitTime
		}
	}

	return sampled
}

func (a *Analyzer) backtrackBranch(commits []*entity.Commit) []*entity.Commit {
	if len(commits) == 0 {
		return commits
	}

	// Build parent-child relationships
	commitMap := make(map[string]*entity.Commit)
	for _, c := range commits {
		commitMap[c.Hash] = c
	}

	// Find commits on the main branch
	masterCommits := make([]*entity.Commit, 0)
	current := commits[0]

	for current != nil {
		// Apply date filters
		includeCommit := true
		if a.config.Since != nil && current.Timestamp.Before(*a.config.Since) {
			// Skip commits before the since date, but continue traversing
			includeCommit = false
		}
		if a.config.Until != nil && current.Timestamp.After(*a.config.Until) {
			// Skip commits after the until date, but continue traversing
			includeCommit = false
		}

		if includeCommit {
			masterCommits = append(masterCommits, current)
		}
		a.progress.UpdateProgress(len(masterCommits))

		// Find first parent
		var next *entity.Commit
		if len(current.ParentIDs) > 0 {
			next = commitMap[current.ParentIDs[0]]
		}

		// Stop if we've gone before the since date
		if a.config.Since != nil && next != nil && next.Timestamp.Before(*a.config.Since) {
			// Continue for a bit more to ensure we don't miss commits at the boundary
			if current.Timestamp.Sub(next.Timestamp) > 30*24*time.Hour {
				break
			}
		}

		current = next
	}

	return masterCommits
}

func (a *Analyzer) discoverEntries(commits []*entity.Commit) ([][]entity.CommitEntry, error) {
	// For small number of commits, use sequential
	if len(commits) <= 2 {
		return a.discoverEntriesSequential(commits)
	}

	// For more commits, use careful parallel processing
	return a.discoverEntriesParallel(commits)
}

func (a *Analyzer) discoverEntriesSequential(commits []*entity.Commit) ([][]entity.CommitEntry, error) {
	entries := make([][]entity.CommitEntry, len(commits))

	for i, commit := range commits {
		// GetTreeEntries from CachedGitRepository will handle caching
		commitEntries, err := a.gitRepo.GetTreeEntries(commit.Hash)
		if err != nil {
			// Log the error but continue with empty entries for this commit
			fmt.Fprintf(os.Stderr, "Warning: Failed to get tree for commit %s: %v\n", commit.Hash[:8], err)
			entries[i] = []entity.CommitEntry{}
			a.progress.UpdateProgress(i + 1)
			continue
		}

		filtered := a.filterEntries(commitEntries)
		entries[i] = filtered

		a.progress.UpdateProgress(i + 1)
	}

	return entries, nil
}

func (a *Analyzer) discoverEntriesParallel(commits []*entity.Commit) ([][]entity.CommitEntry, error) {
	entries := make([][]entity.CommitEntry, len(commits))

	type workItem struct {
		index  int
		commit *entity.Commit
	}

	type result struct {
		index   int
		entries []entity.CommitEntry
		err     error
	}

	jobs := make(chan workItem, len(commits))
	results := make(chan result, len(commits))

	// Limit to 2 workers to avoid overwhelming git operations
	numWorkers := 2
	if len(commits) == 1 {
		numWorkers = 1
	}

	var wg sync.WaitGroup
	for w := 0; w < numWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobs {
				commitEntries, err := a.gitRepo.GetTreeEntries(item.commit.Hash)
				if err != nil {
					fmt.Fprintf(os.Stderr, "Warning: Failed to get tree for commit %s: %v\n", item.commit.Hash[:8], err)
					results <- result{
						index:   item.index,
						entries: []entity.CommitEntry{},
						err:     nil, // Don't propagate error
					}
					continue
				}

				filtered := a.filterEntries(commitEntries)
				results <- result{
					index:   item.index,
					entries: filtered,
					err:     nil,
				}
			}
		}()
	}

	// Send jobs
	go func() {
		for i, commit := range commits {
			jobs <- workItem{index: i, commit: commit}
		}
		close(jobs)
	}()

	// Close results when workers are done
	go func() {
		wg.Wait()
		close(results)
	}()

	// Collect results
	processed := 0
	for r := range results {
		if r.err != nil {
			return nil, r.err
		}
		entries[r.index] = r.entries
		processed++
		a.progress.UpdateProgress(processed)
	}

	return entries, nil
}

func (a *Analyzer) filterEntries(entries []entity.CommitEntry) []entity.CommitEntry {
	filtered := make([]entity.CommitEntry, 0)

	for _, entry := range entries {
		if a.shouldProcessFile(entry.Path) {
			filtered = append(filtered, entry)
		}
	}

	return filtered
}

func (a *Analyzer) shouldProcessFile(path string) bool {
	// Check only patterns
	if len(a.config.OnlyPatterns) > 0 {
		matched := false
		for _, pattern := range a.config.OnlyPatterns {
			if match, _ := regexp.MatchString(pattern, path); match {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}

	// Check ignore patterns
	for _, pattern := range a.config.IgnorePatterns {
		if match, _ := regexp.MatchString(pattern, path); match {
			return false
		}
	}

	return true
}

func (a *Analyzer) analyzeHistory(commits []*entity.Commit, entries [][]entity.CommitEntry) ([]map[string]entity.FileHistogram, error) {
	histograms := make([]map[string]entity.FileHistogram, len(commits))
	processed := 0

	// For very large repositories, sample files more aggressively
	maxFilesPerCommit := 100 // Reduced from 500

	for i, commit := range commits {
		histograms[i] = make(map[string]entity.FileHistogram)

		// Limit files per commit for performance
		filesToAnalyze := entries[i]
		if len(filesToAnalyze) > maxFilesPerCommit {
			// Sample files evenly
			sampled := make([]entity.CommitEntry, 0, maxFilesPerCommit)
			step := len(filesToAnalyze) / maxFilesPerCommit
			if step < 1 {
				step = 1
			}
			for j := 0; j < len(filesToAnalyze) && len(sampled) < maxFilesPerCommit; j += step {
				sampled = append(sampled, filesToAnalyze[j])
			}
			filesToAnalyze = sampled
		}

		for _, entry := range filesToAnalyze {
			hist, err := a.analyzeFile(commit.Hash, entry.Path)
			if err != nil {
				continue // Skip files that can't be analyzed
			}

			histograms[i][entry.Path] = hist
			processed++
			a.progress.UpdateProgress(processed)
		}
	}

	return histograms, nil
}

func (a *Analyzer) analyzeFile(commitHash, path string) (entity.FileHistogram, error) {
	// Skip blame for certain file types that are typically large or binary
	ext := filepath.Ext(path)
	skipBlameExts := map[string]bool{
		".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".svg": true,
		".pdf": true, ".zip": true, ".tar": true, ".gz": true,
		".woff": true, ".woff2": true, ".ttf": true, ".eot": true,
		".mp4": true, ".mp3": true, ".wav": true,
		".lock": true, ".sum": true, // package lock files can be huge
	}

	if skipBlameExts[ext] {
		return a.getSimpleFileHistogram(commitHash, path)
	}

	result, err := a.gitRepo.Blame(commitHash, path)
	if err != nil {
		// Fallback to simple line counting for binary files
		return a.getSimpleFileHistogram(commitHash, path)
	}

	histogram := make(entity.FileHistogram)
	dir := getTopDir(path)

	for _, line := range result.Lines {
		domain := line.Author.GetDomain()

		// Get the year when this line was added for cohort
		lineCommit, _ := a.gitRepo.GetCommit(line.CommitHash)
		if lineCommit != nil {
			cohortYear := lineCommit.Timestamp.Year()
			cohortKey := fmt.Sprintf("Code added in %d", cohortYear)
			histogram[fmt.Sprintf("%s:%s", entity.KeyTypeCohort, cohortKey)]++
		}

		// Increment counters
		histogram[fmt.Sprintf("%s:%s", entity.KeyTypeAuthor, line.Author.Name)]++
		histogram[fmt.Sprintf("%s:%s", entity.KeyTypeExt, ext)]++
		histogram[fmt.Sprintf("%s:%s", entity.KeyTypeDir, dir)]++
		histogram[fmt.Sprintf("%s:%s", entity.KeyTypeDomain, domain)]++
	}

	return histogram, nil
}

func (a *Analyzer) getSimpleFileHistogram(commitHash, path string) (entity.FileHistogram, error) {
	content, err := a.gitRepo.GetFileContent(commitHash, path)
	if err != nil {
		return nil, err
	}

	lines := strings.Split(string(content), "\n")
	histogram := make(entity.FileHistogram)

	ext := filepath.Ext(path)
	dir := getTopDir(path)

	// Simple counting - attribute all lines to "unknown"
	histogram[fmt.Sprintf("%s:unknown", entity.KeyTypeAuthor)] = len(lines)
	histogram[fmt.Sprintf("%s:%s", entity.KeyTypeExt, ext)] = len(lines)
	histogram[fmt.Sprintf("%s:%s", entity.KeyTypeDir, dir)] = len(lines)

	return histogram, nil
}

func (a *Analyzer) countTotalEntries(entries [][]entity.CommitEntry) int {
	total := 0
	for _, e := range entries {
		total += len(e)
	}
	return total
}

func (a *Analyzer) aggregateResults(commits []*entity.Commit, histograms []map[string]entity.FileHistogram) *entity.AnalysisResult {
	// Initialize result structure
	result := &entity.AnalysisResult{
		Cohorts:  entity.CohortData{},
		Authors:  entity.AuthorData{},
		Exts:     entity.ExtensionData{},
		Dirs:     entity.DirectoryData{},
		Domains:  entity.DomainData{},
		Survival: entity.SurvivalData{},
	}

	// Collect timestamps
	for _, commit := range commits {
		result.Cohorts.Ts = append(result.Cohorts.Ts, commit.Timestamp)
	}

	// Aggregate by type
	a.aggregateByType(histograms, result)

	return result
}

func (a *Analyzer) aggregateByType(histograms []map[string]entity.FileHistogram, result *entity.AnalysisResult) {
	// Collect all unique labels
	cohortLabels := make(map[string]bool)
	authorLabels := make(map[string]bool)
	extLabels := make(map[string]bool)
	dirLabels := make(map[string]bool)
	domainLabels := make(map[string]bool)

	for _, commitHist := range histograms {
		for _, fileHist := range commitHist {
			for key := range fileHist {
				parts := strings.SplitN(key, ":", 2)
				if len(parts) != 2 {
					continue
				}

				switch entity.KeyType(parts[0]) {
				case entity.KeyTypeCohort:
					cohortLabels[parts[1]] = true
				case entity.KeyTypeAuthor:
					authorLabels[parts[1]] = true
				case entity.KeyTypeExt:
					extLabels[parts[1]] = true
				case entity.KeyTypeDir:
					dirLabels[parts[1]] = true
				case entity.KeyTypeDomain:
					domainLabels[parts[1]] = true
				}
			}
		}
	}

	// Convert to sorted slices
	result.Cohorts.Labels = sortedKeys(cohortLabels)
	result.Authors.Labels = sortedKeys(authorLabels)
	result.Exts.Labels = sortedKeys(extLabels)
	result.Dirs.Labels = sortedKeys(dirLabels)
	result.Domains.Labels = sortedKeys(domainLabels)

	// Initialize data arrays
	result.Cohorts.Y = make([][]int, len(result.Cohorts.Labels))
	result.Authors.Y = make([][]int, len(result.Authors.Labels))
	result.Exts.Y = make([][]int, len(result.Exts.Labels))
	result.Dirs.Y = make([][]int, len(result.Dirs.Labels))
	result.Domains.Y = make([][]int, len(result.Domains.Labels))

	for i := range result.Cohorts.Y {
		result.Cohorts.Y[i] = make([]int, len(histograms))
	}
	for i := range result.Authors.Y {
		result.Authors.Y[i] = make([]int, len(histograms))
	}
	for i := range result.Exts.Y {
		result.Exts.Y[i] = make([]int, len(histograms))
	}
	for i := range result.Dirs.Y {
		result.Dirs.Y[i] = make([]int, len(histograms))
	}
	for i := range result.Domains.Y {
		result.Domains.Y[i] = make([]int, len(histograms))
	}

	// Fill data
	for commitIdx, commitHist := range histograms {
		for _, fileHist := range commitHist {
			for key, count := range fileHist {
				parts := strings.SplitN(key, ":", 2)
				if len(parts) != 2 {
					continue
				}

				switch entity.KeyType(parts[0]) {
				case entity.KeyTypeCohort:
					idx := indexOf(result.Cohorts.Labels, parts[1])
					if idx >= 0 {
						result.Cohorts.Y[idx][commitIdx] += count
					}
				case entity.KeyTypeAuthor:
					idx := indexOf(result.Authors.Labels, parts[1])
					if idx >= 0 {
						result.Authors.Y[idx][commitIdx] += count
					}
				case entity.KeyTypeExt:
					idx := indexOf(result.Exts.Labels, parts[1])
					if idx >= 0 {
						result.Exts.Y[idx][commitIdx] += count
					}
				case entity.KeyTypeDir:
					idx := indexOf(result.Dirs.Labels, parts[1])
					if idx >= 0 {
						result.Dirs.Y[idx][commitIdx] += count
					}
				case entity.KeyTypeDomain:
					idx := indexOf(result.Domains.Labels, parts[1])
					if idx >= 0 {
						result.Domains.Y[idx][commitIdx] += count
					}
				}
			}
		}
	}

	// Copy timestamps to all data structures
	result.Cohorts.Ts = result.Cohorts.Ts // Already set
	result.Authors.Ts = result.Cohorts.Ts
	result.Exts.Ts = result.Cohorts.Ts
	result.Dirs.Ts = result.Cohorts.Ts
	result.Domains.Ts = result.Cohorts.Ts
}

func getTopDir(path string) string {
	// If path contains a slash, return the top directory with trailing slash
	if idx := strings.Index(path, "/"); idx >= 0 {
		return path[:idx+1]
	}
	// If no slash, it's a root-level file, return "/"
	return "/"
}

func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	// Simple sort - in production you'd use sort.Strings()
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[i] > keys[j] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	return keys
}

func indexOf(slice []string, item string) int {
	for i, s := range slice {
		if s == item {
			return i
		}
	}
	return -1
}
