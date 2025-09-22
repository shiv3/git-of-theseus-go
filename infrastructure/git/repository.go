package git

import (
	"fmt"
	"strings"
	"sync"

	"github.com/git-of-theseus-go/domain/entity"
	"github.com/git-of-theseus-go/domain/repository"
	git "github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"
)

type gitRepository struct {
	repo        *git.Repository
	commitCache map[plumbing.Hash]*object.Commit
	cacheMutex  sync.RWMutex
}

func NewGitRepository() repository.GitRepository {
	return &gitRepository{
		commitCache: make(map[plumbing.Hash]*object.Commit),
	}
}

func (g *gitRepository) Open(path string) error {
	repo, err := git.PlainOpen(path)
	if err != nil {
		return fmt.Errorf("failed to open repository: %w", err)
	}
	g.repo = repo
	return nil
}

func (g *gitRepository) Close() error {
	// go-git doesn't require explicit closing
	g.repo = nil
	return nil
}

func (g *gitRepository) GetCommit(hash string) (*entity.Commit, error) {
	h := plumbing.NewHash(hash)
	commit, err := g.repo.CommitObject(h)
	if err != nil {
		return nil, fmt.Errorf("failed to get commit: %w", err)
	}

	return g.convertCommit(commit), nil
}

func (g *gitRepository) GetHead() (*entity.Commit, error) {
	ref, err := g.repo.Head()
	if err != nil {
		return nil, fmt.Errorf("failed to get HEAD: %w", err)
	}

	commit, err := g.repo.CommitObject(ref.Hash())
	if err != nil {
		return nil, fmt.Errorf("failed to get HEAD commit: %w", err)
	}

	return g.convertCommit(commit), nil
}

func (g *gitRepository) GetBranchHead(branch string) (*entity.Commit, error) {
	// Try local branch first
	ref, err := g.repo.Reference(plumbing.NewBranchReferenceName(branch), true)
	if err != nil {
		// Try remote branch
		ref, err = g.repo.Reference(plumbing.NewRemoteReferenceName("origin", branch), true)
		if err != nil {
			return nil, fmt.Errorf("failed to find branch %s: %w", branch, err)
		}
	}

	commit, err := g.repo.CommitObject(ref.Hash())
	if err != nil {
		return nil, fmt.Errorf("failed to get branch HEAD commit: %w", err)
	}

	return g.convertCommit(commit), nil
}

func (g *gitRepository) GetCommitsByBranch(branch string) ([]*entity.Commit, error) {
	ref, err := g.repo.Reference(plumbing.NewBranchReferenceName(branch), true)
	if err != nil {
		// Try remote branch
		ref, err = g.repo.Reference(plumbing.NewRemoteReferenceName("origin", branch), true)
		if err != nil {
			return nil, fmt.Errorf("failed to find branch %s: %w", branch, err)
		}
	}

	iter, err := g.repo.Log(&git.LogOptions{From: ref.Hash()})
	if err != nil {
		return nil, fmt.Errorf("failed to get log: %w", err)
	}

	var commits []*entity.Commit
	err = iter.ForEach(func(c *object.Commit) error {
		commits = append(commits, g.convertCommit(c))
		return nil
	})

	if err != nil {
		return nil, fmt.Errorf("failed to iterate commits: %w", err)
	}

	return commits, nil
}

func (g *gitRepository) GetAllCommits() ([]*entity.Commit, error) {
	iter, err := g.repo.CommitObjects()
	if err != nil {
		return nil, fmt.Errorf("failed to get commits: %w", err)
	}

	var commits []*entity.Commit
	err = iter.ForEach(func(c *object.Commit) error {
		commits = append(commits, g.convertCommit(c))
		return nil
	})

	if err != nil {
		return nil, fmt.Errorf("failed to iterate commits: %w", err)
	}

	return commits, nil
}

func (g *gitRepository) GetTreeEntries(commitHash string) ([]entity.CommitEntry, error) {
	hash := plumbing.NewHash(commitHash)
	commit, err := g.repo.CommitObject(hash)
	if err != nil {
		return nil, fmt.Errorf("failed to get commit: %w", err)
	}

	tree, err := commit.Tree()
	if err != nil {
		return nil, fmt.Errorf("failed to get tree: %w", err)
	}

	// Pre-allocate with estimated capacity to reduce allocations
	entries := make([]entity.CommitEntry, 0, 100)

	err = tree.Files().ForEach(func(f *object.File) error {
		entries = append(entries, entity.CommitEntry{
			Path: f.Name,
			Hash: f.Hash.String(),
		})
		return nil
	})

	if err != nil {
		return nil, fmt.Errorf("failed to iterate files: %w", err)
	}

	return entries, nil
}

func (g *gitRepository) GetFileContent(commitHash, path string) ([]byte, error) {
	hash := plumbing.NewHash(commitHash)
	commit, err := g.repo.CommitObject(hash)
	if err != nil {
		return nil, fmt.Errorf("failed to get commit: %w", err)
	}

	tree, err := commit.Tree()
	if err != nil {
		return nil, fmt.Errorf("failed to get tree: %w", err)
	}

	file, err := tree.File(path)
	if err != nil {
		return nil, fmt.Errorf("failed to get file: %w", err)
	}

	content, err := file.Contents()
	if err != nil {
		return nil, fmt.Errorf("failed to get file content: %w", err)
	}

	return []byte(content), nil
}

func (g *gitRepository) getCommitCached(hash plumbing.Hash) (*object.Commit, error) {
	// Check cache first
	g.cacheMutex.RLock()
	if commit, exists := g.commitCache[hash]; exists {
		g.cacheMutex.RUnlock()
		return commit, nil
	}
	g.cacheMutex.RUnlock()

	// Not in cache, fetch it
	commit, err := g.repo.CommitObject(hash)
	if err != nil {
		return nil, err
	}

	// Store in cache
	g.cacheMutex.Lock()
	g.commitCache[hash] = commit
	g.cacheMutex.Unlock()

	return commit, nil
}

func (g *gitRepository) Blame(commitHash, path string) (*entity.BlameResult, error) {
	hash := plumbing.NewHash(commitHash)
	commit, err := g.repo.CommitObject(hash)
	if err != nil {
		return nil, fmt.Errorf("failed to get commit: %w", err)
	}

	blameResult, err := git.Blame(commit, path)
	if err != nil {
		return nil, fmt.Errorf("blame failed: %w", err)
	}

	result := &entity.BlameResult{
		Lines: make([]entity.BlameLine, 0, len(blameResult.Lines)),
	}

	// Collect unique hashes to batch fetch
	uniqueHashes := make(map[plumbing.Hash]bool)
	for _, line := range blameResult.Lines {
		uniqueHashes[line.Hash] = true
	}

	// Pre-fetch all commits for better performance
	for h := range uniqueHashes {
		g.getCommitCached(h)
	}

	for _, line := range blameResult.Lines {
		lineCommit, err := g.getCommitCached(line.Hash)
		if err != nil {
			continue
		}

		result.Lines = append(result.Lines, entity.BlameLine{
			CommitHash: line.Hash.String(),
			Author: entity.Author{
				Name:  lineCommit.Author.Name,
				Email: lineCommit.Author.Email,
			},
			Content: line.Text,
		})
	}

	return result, nil
}

func (g *gitRepository) convertCommit(c *object.Commit) *entity.Commit {
	parentIDs := make([]string, len(c.ParentHashes))
	for i, h := range c.ParentHashes {
		parentIDs[i] = h.String()
	}

	return &entity.Commit{
		Hash: c.Hash.String(),
		Author: entity.Author{
			Name:  c.Author.Name,
			Email: c.Author.Email,
		},
		Timestamp: c.Author.When,
		Message:   strings.TrimSpace(c.Message),
		ParentIDs: parentIDs,
	}
}
