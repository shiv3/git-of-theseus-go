package git

import (
	"os/exec"
	"strings"

	"github.com/git-of-theseus-go/domain/entity"
	"github.com/git-of-theseus-go/domain/repository"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"
)

// OptimizedGitRepository uses native git commands for better performance
type OptimizedGitRepository struct {
	*gitRepository
	repoPath string
}

func NewOptimizedGitRepository() repository.GitRepository {
	return &OptimizedGitRepository{
		gitRepository: &gitRepository{
			commitCache: make(map[plumbing.Hash]*object.Commit),
		},
	}
}

func (o *OptimizedGitRepository) Open(path string) error {
	o.repoPath = path
	return o.gitRepository.Open(path)
}

func (o *OptimizedGitRepository) Blame(commitHash, path string) (*entity.BlameResult, error) {
	// Check if git command is available
	if _, err := exec.LookPath("git"); err == nil {
		// Use native git blame for much better performance
		result, err := NativeBlame(o.repoPath, commitHash, path)
		if err == nil {
			return result, nil
		}
		// Fallback to go-git if native blame fails
	}

	// Fallback to go-git implementation
	return o.gitRepository.Blame(commitHash, path)
}

// GetFileList gets list of files in a commit using native git (faster)
func (o *OptimizedGitRepository) GetFileList(commitHash string) ([]string, error) {
	cmd := exec.Command("git", "-C", o.repoPath, "ls-tree", "-r", "--name-only", commitHash)
	output, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	files := strings.Split(strings.TrimSpace(string(output)), "\n")
	return files, nil
}
