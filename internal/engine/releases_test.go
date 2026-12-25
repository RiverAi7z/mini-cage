package engine

import (
	"testing"
	"time"
)

func TestSavedReleases(t *testing.T) {
	t.Setenv("CAGE_DATA", t.TempDir())
	if list, at := SavedReleases(); list != nil || !at.IsZero() {
		t.Fatalf("kept before anything was: %v %v", list, at)
	}
	SaveReleases([]Release{{Version: "v1.20.0", URL: "https://example.com/m.gz", SHA256: "ab"}})
	list, at := SavedReleases()
	if len(list) != 1 || list[0].Version != "v1.20.0" || list[0].SHA256 != "ab" || time.Since(at) > time.Minute {
		t.Fatalf("got %+v at %v", list, at)
	}
}
