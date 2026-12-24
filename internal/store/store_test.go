package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckWorkdir(t *testing.T) {
	top := t.TempDir()
	root := filepath.Join(top, "support", "Cage")
	project := filepath.Join(top, "project")
	for _, dir := range []string{filepath.Join(root, "envs"), project} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CAGE_DATA", root)
	link := filepath.Join(top, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	if err := CheckWorkdir(project); err != nil {
		t.Errorf("a project folder: %v", err)
	}
	for _, dir := range []string{"/", top, root, filepath.Join(root, "envs"), link,
		strings.ToUpper(root), filepath.Join(top, "missing"), "relative"} {
		if CheckWorkdir(dir) == nil {
			t.Errorf("accepted %s", dir)
		}
	}
}
