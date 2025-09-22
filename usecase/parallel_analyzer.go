package usecase

import (
	"runtime"
	"sync"

	"github.com/git-of-theseus-go/domain/entity"
)

// ParallelAnalyzer wraps Analyzer to add parallel processing capabilities
type ParallelAnalyzer struct {
	*Analyzer
	numWorkers int
}

func NewParallelAnalyzer(analyzer *Analyzer, numWorkers int) *ParallelAnalyzer {
	if numWorkers <= 0 {
		numWorkers = runtime.NumCPU() * 2 // Use 2x CPUs for I/O bound work
	}
	// Cap at reasonable maximum
	if numWorkers > 32 {
		numWorkers = 32
	}
	return &ParallelAnalyzer{
		Analyzer:   analyzer,
		numWorkers: numWorkers,
	}
}

func (p *ParallelAnalyzer) analyzeHistoryParallel(commits []*entity.Commit, entries [][]entity.CommitEntry) ([]map[string]entity.FileHistogram, error) {
	histograms := make([]map[string]entity.FileHistogram, len(commits))

	// Count total entries for progress
	totalEntries := 0
	for _, e := range entries {
		totalEntries += len(e)
	}

	// Create work items
	type workItem struct {
		commitIdx int
		commit    *entity.Commit
		entry     entity.CommitEntry
	}

	// Create channels with larger buffers for better throughput
	jobs := make(chan workItem, 1000)
	results := make(chan struct {
		commitIdx int
		path      string
		hist      entity.FileHistogram
		err       error
	}, 1000)

	// Initialize histogram maps
	for i := range histograms {
		histograms[i] = make(map[string]entity.FileHistogram)
	}

	// Start workers
	var wg sync.WaitGroup
	for w := 0; w < p.numWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobs {
				hist, err := p.analyzeFile(item.commit.Hash, item.entry.Path)
				results <- struct {
					commitIdx int
					path      string
					hist      entity.FileHistogram
					err       error
				}{
					commitIdx: item.commitIdx,
					path:      item.entry.Path,
					hist:      hist,
					err:       err,
				}
			}
		}()
	}

	// Send jobs
	go func() {
		for i, commit := range commits {
			for _, entry := range entries[i] {
				jobs <- workItem{
					commitIdx: i,
					commit:    commit,
					entry:     entry,
				}
			}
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
	for result := range results {
		if result.err == nil && result.hist != nil {
			histograms[result.commitIdx][result.path] = result.hist
		}
		processed++
		p.progress.UpdateProgress(processed)
	}

	return histograms, nil
}

func (p *ParallelAnalyzer) discoverEntriesParallel(commits []*entity.Commit) ([][]entity.CommitEntry, error) {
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

	// Start workers - limit to avoid go-git concurrent access issues
	numWorkers := p.numWorkers
	if numWorkers > 2 {
		numWorkers = 2 // Limit to 2 workers to avoid go-git file handle issues
	}

	var wg sync.WaitGroup
	for w := 0; w < numWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobs {
				commitEntries, err := p.gitRepo.GetTreeEntries(item.commit.Hash)
				if err != nil {
					results <- result{
						index:   item.index,
						entries: []entity.CommitEntry{},
						err:     err,
					}
					continue
				}

				filtered := p.filterEntries(commitEntries)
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
		p.progress.UpdateProgress(processed)
	}

	return entries, nil
}

func (p *ParallelAnalyzer) Analyze() (*entity.AnalysisResult, error) {
	// Get and sample commits in one step (like Python version)
	p.progress.StartPhase("Sampling commits", -1)
	sampledCommits, err := p.getAndSampleCommits()
	if err != nil {
		return nil, err
	}
	p.progress.EndPhase()

	// Discover entries - use sequential to avoid go-git issues
	p.progress.StartPhase("Discovering entries", len(sampledCommits))
	entries, err := p.discoverEntries(sampledCommits)
	if err != nil {
		return nil, err
	}
	p.progress.EndPhase()

	// Analyze commit history with parallel processing
	p.progress.StartPhase("Analyzing commit history", p.countTotalEntries(entries))
	histograms, err := p.analyzeHistoryParallel(sampledCommits, entries)
	if err != nil {
		return nil, err
	}
	p.progress.EndPhase()

	// Aggregate results
	result := p.aggregateResults(sampledCommits, histograms)

	return result, nil
}
