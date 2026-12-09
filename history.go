package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

const historyLimit = 50

func loadHistory(path string) ([]*Job, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var stored []*Job
	if err := json.NewDecoder(f).Decode(&stored); err != nil {
		return nil, err
	}
	jobs := stored[:0]
	for _, job := range stored {
		if job != nil && terminal(job.Status) {
			jobs = append(jobs, job)
			if len(jobs) == historyLimit {
				break
			}
		}
	}
	return jobs, nil
}

func saveHistory(path string, jobs []Job) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".history-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	writeErr := json.NewEncoder(f).Encode(jobs)
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// completedJobs must be called with m.mu held.
func (m *Manager) completedJobs() []Job {
	jobs := make([]Job, 0, len(m.jobs))
	for _, job := range m.jobs {
		if terminal(job.Status) {
			jobs = append(jobs, *job)
			if len(jobs) == historyLimit {
				break
			}
		}
	}
	return jobs
}
