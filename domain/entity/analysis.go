package entity

import "time"

type AnalysisResult struct {
	Cohorts  CohortData
	Authors  AuthorData
	Exts     ExtensionData
	Dirs     DirectoryData
	Domains  DomainData
	Survival SurvivalData
}

type CohortData struct {
	Y      [][]int     `json:"y"`
	Ts     []time.Time `json:"ts"`
	Labels []string    `json:"labels"`
}

type AuthorData struct {
	Y      [][]int     `json:"y"`
	Ts     []time.Time `json:"ts"`
	Labels []string    `json:"labels"`
}

type ExtensionData struct {
	Y      [][]int     `json:"y"`
	Ts     []time.Time `json:"ts"`
	Labels []string    `json:"labels"`
}

type DirectoryData struct {
	Y      [][]int     `json:"y"`
	Ts     []time.Time `json:"ts"`
	Labels []string    `json:"labels"`
}

type DomainData struct {
	Y      [][]int     `json:"y"`
	Ts     []time.Time `json:"ts"`
	Labels []string    `json:"labels"`
}

type SurvivalData struct {
	Y      []float64   `json:"y"`
	Ts     []time.Time `json:"ts"`
	Labels []int       `json:"labels"`
}

type FileHistogram map[string]int

type KeyType string

const (
	KeyTypeCohort KeyType = "cohort"
	KeyTypeExt    KeyType = "ext"
	KeyTypeAuthor KeyType = "author"
	KeyTypeDir    KeyType = "dir"
	KeyTypeDomain KeyType = "domain"
	KeyTypeSHA    KeyType = "sha"
)
