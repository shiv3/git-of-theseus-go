package repository

import (
	"github.com/git-of-theseus-go/domain/entity"
)

type GitRepository interface {
	Open(path string) error
	Close() error

	GetCommit(hash string) (*entity.Commit, error)
	GetCommitsByBranch(branch string) ([]*entity.Commit, error)
	GetAllCommits() ([]*entity.Commit, error)
	GetBranchHead(branch string) (*entity.Commit, error)
	GetHead() (*entity.Commit, error)

	GetTreeEntries(commitHash string) ([]entity.CommitEntry, error)
	GetFileContent(commitHash, path string) ([]byte, error)

	Blame(commitHash, path string) (*entity.BlameResult, error)
}

type FileRepository interface {
	WriteJSON(path string, data interface{}) error
	FileExists(path string) bool
}
