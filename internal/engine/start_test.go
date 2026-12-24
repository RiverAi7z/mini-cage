package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"minicage/internal/store"
)

// Start runs this program as the engine: here it only claims, starts a
// process of its own that stays, and leaves when told to.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "engine" {
		lock, err := claim(os.Args[2])
		if err != nil {
			os.Exit(2)
		}
		defer lock.Close()
		exec.Command("/bin/sleep", "5").Start()
		leave := filepath.Join(store.EnvDir(os.Args[2]), "leave")
		for range 500 {
			if _, err := os.Stat(leave); err == nil {
				os.Stdout.WriteString("left\n")
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		os.Exit(3)
	}
	os.Exit(m.Run())
}

func TestStartHoldsFromTheFirst(t *testing.T) {
	t.Setenv("CAGE_DATA", t.TempDir())
	const id = "e"
	dir := store.EnvDir(id)
	// Left by a run before.
	os.MkdirAll(filepath.Join(dir, "ctl"), 0o700)
	os.WriteFile(filepath.Join(dir, "ctl", "ready"), nil, 0o600)
	os.WriteFile(filepath.Join(dir, "hold"), []byte(HoldOffline), 0o600)
	if err := Start(id); err != nil {
		t.Fatal(err)
	}
	// At once, before the engine has had time to do anything.
	if !store.Running(id) || Read(id).Stage != StageBoot {
		t.Fatalf("running %v, %+v", store.Running(id), Read(id))
	}
	// Asked again, it starts no second one.
	if err := Start(id); err != nil {
		t.Fatal(err)
	}
	if _, err := claim(id); err != store.ErrRunning {
		t.Fatalf("claimed twice: %v", err)
	}
	os.WriteFile(filepath.Join(dir, "leave"), nil, 0o600)
	for range 200 {
		if !store.Running(id) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Free again, though what it started still runs.
	if store.Running(id) {
		t.Fatal("still taken after the engine left")
	}
	if log, _ := os.ReadFile(filepath.Join(dir, "engine.log")); string(log) != "left\n" {
		t.Errorf("log %q", log)
	}
}

func TestLookingDoesNotTake(t *testing.T) {
	t.Setenv("CAGE_DATA", t.TempDir())
	os.MkdirAll(store.EnvDir("e"), 0o700)
	lock, err := store.Claim("e")
	if err != nil {
		t.Fatal(err)
	}
	lock.Close()
	stop := make(chan struct{})
	defer close(stop)
	// Many looking at once neither see each other nor keep an engine out.
	seen := make(chan bool, 1)
	for range 4 {
		go func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				if store.Running("e") {
					select {
					case seen <- true:
					default:
					}
				}
			}
		}()
	}
	time.Sleep(100 * time.Millisecond)
	if len(seen) != 0 {
		t.Error("one looker took another for an engine")
	}
	for range 20 {
		lock, err := store.Claim("e")
		if err != nil {
			t.Fatal(err)
		}
		lock.Close()
	}
}
