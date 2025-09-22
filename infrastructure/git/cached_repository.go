package git

import (
	"sync"

	"github.com/git-of-theseus-go/domain/entity"
	"github.com/git-of-theseus-go/domain/repository"
)

// CachedGitRepository wraps a GitRepository with caching
type CachedGitRepository struct {
	repo repository.GitRepository

	// Caches
	commitCache   map[string]*entity.Commit
	commitCacheMu sync.RWMutex

	treeCache   map[string][]entity.CommitEntry
	treeCacheMu sync.RWMutex

	contentCache   map[string][]byte
	contentCacheMu sync.RWMutex

	blameCache   map[string]*entity.BlameResult
	blameCacheMu sync.RWMutex
}

func NewCachedGitRepository(repo repository.GitRepository) repository.GitRepository {
	return &CachedGitRepository{
		repo:         repo,
		commitCache:  make(map[string]*entity.Commit),
		treeCache:    make(map[string][]entity.CommitEntry),
		contentCache: make(map[string][]byte),
		blameCache:   make(map[string]*entity.BlameResult),
	}
}

func (c *CachedGitRepository) Open(path string) error {
	return c.repo.Open(path)
}

func (c *CachedGitRepository) Close() error {
	// Clear caches
	c.commitCache = nil
	c.treeCache = nil
	c.contentCache = nil
	return c.repo.Close()
}

func (c *CachedGitRepository) GetCommit(hash string) (*entity.Commit, error) {
	// Check cache first
	c.commitCacheMu.RLock()
	if commit, exists := c.commitCache[hash]; exists {
		c.commitCacheMu.RUnlock()
		return commit, nil
	}
	c.commitCacheMu.RUnlock()

	// Fetch from underlying repo
	commit, err := c.repo.GetCommit(hash)
	if err != nil {
		return nil, err
	}

	// Store in cache
	c.commitCacheMu.Lock()
	c.commitCache[hash] = commit
	c.commitCacheMu.Unlock()

	return commit, nil
}

func (c *CachedGitRepository) GetCommitsByBranch(branch string) ([]*entity.Commit, error) {
	return c.repo.GetCommitsByBranch(branch)
}

func (c *CachedGitRepository) GetAllCommits() ([]*entity.Commit, error) {
	return c.repo.GetAllCommits()
}

func (c *CachedGitRepository) GetTreeEntries(commitHash string) ([]entity.CommitEntry, error) {
	// Check cache first
	c.treeCacheMu.RLock()
	if entries, exists := c.treeCache[commitHash]; exists {
		c.treeCacheMu.RUnlock()
		return entries, nil
	}
	c.treeCacheMu.RUnlock()

	// Fetch from underlying repo
	entries, err := c.repo.GetTreeEntries(commitHash)
	if err != nil {
		return nil, err
	}

	// Store in cache
	c.treeCacheMu.Lock()
	c.treeCache[commitHash] = entries
	c.treeCacheMu.Unlock()

	return entries, nil
}

func (c *CachedGitRepository) GetFileContent(commitHash, path string) ([]byte, error) {
	key := commitHash + ":" + path

	// Check cache first
	c.contentCacheMu.RLock()
	if content, exists := c.contentCache[key]; exists {
		c.contentCacheMu.RUnlock()
		return content, nil
	}
	c.contentCacheMu.RUnlock()

	// Fetch from underlying repo
	content, err := c.repo.GetFileContent(commitHash, path)
	if err != nil {
		return nil, err
	}

	// Store in cache (only if reasonable size)
	if len(content) < 1024*1024 { // Cache files under 1MB
		c.contentCacheMu.Lock()
		c.contentCache[key] = content
		c.contentCacheMu.Unlock()
	}

	return content, nil
}

func (c *CachedGitRepository) GetHead() (*entity.Commit, error) {
	return c.repo.GetHead()
}

func (c *CachedGitRepository) GetBranchHead(branch string) (*entity.Commit, error) {
	return c.repo.GetBranchHead(branch)
}

func (c *CachedGitRepository) Blame(commitHash, path string) (*entity.BlameResult, error) {
	key := commitHash + ":" + path

	// Check cache first
	c.blameCacheMu.RLock()
	if result, exists := c.blameCache[key]; exists {
		c.blameCacheMu.RUnlock()
		return result, nil
	}
	c.blameCacheMu.RUnlock()

	// Fetch from underlying repo
	result, err := c.repo.Blame(commitHash, path)
	if err != nil {
		return nil, err
	}

	// Store in cache (limit cache size to prevent memory issues)
	c.blameCacheMu.Lock()
	if len(c.blameCache) < 1000 { // Limit to 1000 blame results
		c.blameCache[key] = result
	}
	c.blameCacheMu.Unlock()

	return result, nil
}
