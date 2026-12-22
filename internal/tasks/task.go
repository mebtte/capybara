package tasks

import "regexp"

type Task struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
	Definition
}

var (
	taskID       = regexp.MustCompile("^[0-9a-f]{32}$")
	taskRevision = regexp.MustCompile("^[0-9a-f]{64}$")
)

func ValidID(id string) bool             { return taskID.MatchString(id) }
func ValidRevision(revision string) bool { return taskRevision.MatchString(revision) }
