package filesystem

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/git-of-theseus-go/domain/repository"
)

type fileRepository struct{}

func NewFileRepository() repository.FileRepository {
	return &fileRepository{}
}

func (f *fileRepository) WriteJSON(path string, data interface{}) error {
	file, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("failed to create file: %w", err)
	}
	defer file.Close()

	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(data); err != nil {
		return fmt.Errorf("failed to encode JSON: %w", err)
	}

	return nil
}

func (f *fileRepository) FileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
