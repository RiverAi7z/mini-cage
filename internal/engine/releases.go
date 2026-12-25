package engine

// The list of versions is kept once fetched: they change every few weeks, and
// GitHub answers one address only so many times an hour.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"minicage/internal/store"
)

type savedReleases struct {
	At   time.Time
	List []Release
}

func releasesFile() string { return filepath.Join(store.Root(), "releases.json") }

// SaveReleases keeps the list just fetched.
func SaveReleases(list []Release) {
	raw, err := json.Marshal(savedReleases{time.Now(), list})
	if err == nil && os.MkdirAll(store.Root(), 0o700) == nil {
		store.Replace(releasesFile(), raw)
	}
}

// SavedReleases is the list last kept, and when it was fetched.
func SavedReleases() ([]Release, time.Time) {
	var saved savedReleases
	if raw, err := os.ReadFile(releasesFile()); err != nil || json.Unmarshal(raw, &saved) != nil {
		return nil, time.Time{}
	}
	return saved.List, saved.At
}
