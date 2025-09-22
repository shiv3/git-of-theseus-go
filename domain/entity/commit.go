package entity

import (
	"time"
)

type Commit struct {
	Hash      string
	Author    Author
	Timestamp time.Time
	Message   string
	ParentIDs []string
}

type Author struct {
	Name  string
	Email string
}

func (a Author) GetDomain() string {
	atIndex := -1
	for i := len(a.Email) - 1; i >= 0; i-- {
		if a.Email[i] == '@' {
			atIndex = i
			break
		}
	}
	if atIndex >= 0 && atIndex < len(a.Email)-1 {
		return a.Email[atIndex+1:]
	}
	return ""
}

type CommitEntry struct {
	Path string
	Hash string
}

type BlameResult struct {
	Lines []BlameLine
}

type BlameLine struct {
	CommitHash string
	Author     Author
	Content    string
}
