package usecase

import (
	"crypto/md5"
	"fmt"
	"os"
	"sync"

	"github.com/git-of-theseus-go/domain/entity"
)

// IncrementalAnalyzer optimizes by tracking file changes between commits
type IncrementalAnalyzer struct {
	*ParallelAnalyzer
	fileHashCache map[string]string               // Maps "commit:path" to file content hash
	blameCache    map[string]entity.FileHistogram // Maps "hash:path" to histogram
	cacheMutex    sync.RWMutex                    // Protects cache maps
}

func NewIncrementalAnalyzer(analyzer *ParallelAnalyzer) *IncrementalAnalyzer {
	return &IncrementalAnalyzer{
		ParallelAnalyzer: analyzer,
		fileHashCache:    make(map[string]string),
		blameCache:       make(map[string]entity.FileHistogram),
	}
}

func (i *IncrementalAnalyzer) countTotalEntries(entries [][]entity.CommitEntry) int {
	total := 0
	for _, e := range entries {
		// Apply same sampling logic as in Analyze
		count := len(e)
		if count > 100 {
			count = 100
		}
		total += count
	}
	return total
}

func (i *IncrementalAnalyzer) analyzeFileIncremental(commitHash, path string, prevCommitHash string) (entity.FileHistogram, error) {
	// Get file content hash for current commit
	currentKey := fmt.Sprintf("%s:%s", commitHash, path)

	// Check if file content is same as previous commit
	if prevCommitHash != "" {
		prevKey := fmt.Sprintf("%s:%s", prevCommitHash, path)

		// Read lock for checking cache
		i.cacheMutex.RLock()
		prevHash, exists := i.fileHashCache[prevKey]
		i.cacheMutex.RUnlock()

		if exists {
			// Get current file hash
			content, err := i.gitRepo.GetFileContent(commitHash, path)
			if err == nil {
				currentHash := fmt.Sprintf("%x", md5.Sum(content))

				// Write lock for updating cache
				i.cacheMutex.Lock()
				i.fileHashCache[currentKey] = currentHash
				i.cacheMutex.Unlock()

				// If content is same, reuse previous blame result
				if currentHash == prevHash {
					blameKey := fmt.Sprintf("%s:%s", currentHash, path)

					i.cacheMutex.RLock()
					hist, exists := i.blameCache[blameKey]
					i.cacheMutex.RUnlock()

					if exists {
						return hist, nil
					}
				}
			}
		}
	}

	// File changed or no cache, perform regular analysis
	hist, err := i.analyzeFile(commitHash, path)
	if err == nil && hist != nil {
		// Cache the result
		content, _ := i.gitRepo.GetFileContent(commitHash, path)
		if content != nil {
			currentHash := fmt.Sprintf("%x", md5.Sum(content))
			blameKey := fmt.Sprintf("%s:%s", currentHash, path)

			// Write lock for updating both caches
			i.cacheMutex.Lock()
			i.fileHashCache[currentKey] = currentHash
			i.blameCache[blameKey] = hist
			i.cacheMutex.Unlock()
		}
	}

	return hist, err
}

func (i *IncrementalAnalyzer) analyzeHistoryIncrementalParallel(commits []*entity.Commit, entries [][]entity.CommitEntry) ([]map[string]entity.FileHistogram, error) {
	histograms := make([]map[string]entity.FileHistogram, len(commits))

	// Initialize histogram maps
	for idx := range histograms {
		histograms[idx] = make(map[string]entity.FileHistogram)
	}

	// Create work items
	type workItem struct {
		commitIdx      int
		commit         *entity.Commit
		entry          entity.CommitEntry
		prevCommitHash string
	}

	// Use buffered channels for better performance
	jobs := make(chan workItem, 1000)
	results := make(chan struct {
		commitIdx int
		path      string
		hist      entity.FileHistogram
		err       error
	}, 1000)

	// Start workers - limit parallel git processes
	var wg sync.WaitGroup
	numWorkers := i.numWorkers
	if numWorkers > 4 {
		numWorkers = 4 // Limit git processes to avoid system overload
	}

	for w := 0; w < numWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobs {
				hist, err := i.analyzeFileIncremental(item.commit.Hash, item.entry.Path, item.prevCommitHash)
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
		for idx, commit := range commits {
			prevCommitHash := ""
			if idx > 0 {
				prevCommitHash = commits[idx-1].Hash
			}

			// Apply file sampling for large repos
			filesToAnalyze := entries[idx]
			maxFilesPerCommit := 100
			if len(filesToAnalyze) > maxFilesPerCommit {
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
				jobs <- workItem{
					commitIdx:      idx,
					commit:         commit,
					entry:          entry,
					prevCommitHash: prevCommitHash,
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
		i.progress.UpdateProgress(processed)
	}

	return histograms, nil
}

func (i *IncrementalAnalyzer) discoverEntriesParallel(commits []*entity.Commit) ([][]entity.CommitEntry, error) {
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
	numWorkers := i.numWorkers
	if numWorkers > 2 {
		numWorkers = 2 // Limit to 2 workers to avoid go-git file handle issues
	}

	var wg sync.WaitGroup
	for w := 0; w < numWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobs {
				commitEntries, err := i.gitRepo.GetTreeEntries(item.commit.Hash)
				if err != nil {
					// Log the error but continue with empty entries instead of failing
					fmt.Fprintf(os.Stderr, "Warning: Failed to get tree for commit %s: %v\n", item.commit.Hash[:8], err)
					results <- result{
						index:   item.index,
						entries: []entity.CommitEntry{},
						err:     nil, // Don't propagate error, just use empty entries
					}
					continue
				}

				filtered := i.filterEntries(commitEntries)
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
		for idx, commit := range commits {
			jobs <- workItem{index: idx, commit: commit}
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
		i.progress.UpdateProgress(processed)
	}

	return entries, nil
}

func (i *IncrementalAnalyzer) Analyze() (*entity.AnalysisResult, error) {
	// Get and sample commits in one step (like Python version)
	i.progress.StartPhase("Sampling commits", -1)
	sampledCommits, err := i.getAndSampleCommits()
	if err != nil {
		return nil, err
	}
	i.progress.EndPhase()

	// Discover entries - use sequential to avoid go-git issues
	i.progress.StartPhase("Discovering entries", len(sampledCommits))
	entries, err := i.discoverEntries(sampledCommits)
	if err != nil {
		return nil, err
	}
	i.progress.EndPhase()

	// Analyze with incremental optimization using parallel processing
	// Count actual entries after sampling
	actualEntries := 0
	maxFilesPerCommit := 100
	for _, commitEntries := range entries {
		if len(commitEntries) > maxFilesPerCommit {
			actualEntries += maxFilesPerCommit
		} else {
			actualEntries += len(commitEntries)
		}
	}
	i.progress.StartPhase("Analyzing commit history (incremental)", actualEntries)
	histograms, err := i.analyzeHistoryIncrementalParallel(sampledCommits, entries)
	if err != nil {
		return nil, err
	}
	i.progress.EndPhase()

	// Aggregate results
	result := i.aggregateResults(sampledCommits, histograms)

	return result, nil
}
