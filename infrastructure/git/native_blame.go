package git

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/git-of-theseus-go/domain/entity"
)

// NativeBlame uses the native git command for faster blame
func NativeBlame(repoPath, commitHash, filePath string) (*entity.BlameResult, error) {
	// Use native git blame command which is much faster than go-git
	// Add timeout to prevent hanging
	cmd := exec.Command("git", "-C", repoPath, "blame", "--porcelain", commitHash, "--", filePath)

	// Set a shorter timeout (5 seconds per file) to avoid hanging
	output, err := runCommandWithTimeout(cmd, 5)
	if err != nil {
		// Log the error but return empty result instead of failing
		fmt.Fprintf(os.Stderr, "Warning: git blame failed for %s at %s: %v\n", filePath, commitHash[:8], err)
		return &entity.BlameResult{Lines: []entity.BlameLine{}}, nil
	}

	return parseBlameOutput(output)
}

// runCommandWithTimeout runs a command with a timeout in seconds
func runCommandWithTimeout(cmd *exec.Cmd, timeoutSeconds int) ([]byte, error) {
	// Create pipes for stdout and stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}

	// Start the command
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	// Read output
	done := make(chan error, 1)
	output := make(chan []byte, 1)

	go func() {
		var buf bytes.Buffer
		buf.ReadFrom(stdout)
		output <- buf.Bytes()
		done <- cmd.Wait()
	}()

	select {
	case <-time.After(time.Duration(timeoutSeconds) * time.Second):
		// Timeout occurred
		if err := cmd.Process.Kill(); err != nil {
			return nil, fmt.Errorf("failed to kill process: %w", err)
		}
		return nil, fmt.Errorf("command timed out after %d seconds", timeoutSeconds)
	case err := <-done:
		out := <-output
		return out, err
	}
}

// parseBlameOutput parses the porcelain format output from git blame
func parseBlameOutput(output []byte) (*entity.BlameResult, error) {
	result := &entity.BlameResult{
		Lines: make([]entity.BlameLine, 0),
	}

	scanner := bufio.NewScanner(bytes.NewReader(output))

	// Regex to match the first line of each blame entry
	hashLineRegex := regexp.MustCompile(`^([0-9a-f]{40})\s+\d+\s+\d+`)

	var currentCommit string
	var currentAuthor entity.Author
	var skipUntilNext bool

	for scanner.Scan() {
		line := scanner.Text()

		// Check if this is the start of a new blame entry
		if matches := hashLineRegex.FindStringSubmatch(line); matches != nil {
			currentCommit = matches[1]
			skipUntilNext = false
			continue
		}

		// Parse author information
		if strings.HasPrefix(line, "author ") {
			currentAuthor.Name = strings.TrimPrefix(line, "author ")
			continue
		}

		if strings.HasPrefix(line, "author-mail ") {
			email := strings.TrimPrefix(line, "author-mail ")
			email = strings.Trim(email, "<>")
			currentAuthor.Email = email
			continue
		}

		// The actual content line starts with a tab
		if strings.HasPrefix(line, "\t") && !skipUntilNext {
			content := strings.TrimPrefix(line, "\t")
			result.Lines = append(result.Lines, entity.BlameLine{
				CommitHash: currentCommit,
				Author:     currentAuthor,
				Content:    content,
			})
			skipUntilNext = true
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("error parsing blame output: %w", err)
	}

	return result, nil
}

// GitBlameBatch performs blame on multiple files in parallel using native git
func GitBlameBatch(repoPath, commitHash string, files []string, workers int) map[string]*entity.BlameResult {
	results := make(map[string]*entity.BlameResult)
	resultsChan := make(chan struct {
		path   string
		result *entity.BlameResult
	}, len(files))

	// Use sync.WaitGroup to track goroutines
	var wg sync.WaitGroup
	sem := make(chan struct{}, workers)

	for _, file := range files {
		wg.Add(1)
		go func(f string) {
			defer wg.Done()
			sem <- struct{}{}        // Acquire
			defer func() { <-sem }() // Release

			result, _ := NativeBlame(repoPath, commitHash, f)
			resultsChan <- struct {
				path   string
				result *entity.BlameResult
			}{
				path:   f,
				result: result,
			}
		}(file)
	}

	// Close results channel when all workers are done
	go func() {
		wg.Wait()
		close(resultsChan)
	}()

	// Collect results
	for r := range resultsChan {
		if r.result != nil {
			results[r.path] = r.result
		}
	}

	return results
}
