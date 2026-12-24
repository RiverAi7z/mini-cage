package engine

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"minicage/internal/store"
)

func TestDownloadGoesOn(t *testing.T) {
	body := bytes.Repeat([]byte("abcdefgh"), 4096)
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Header.Get("Range"))
		http.ServeContent(w, r, "f", time.Time{}, bytes.NewReader(body))
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "f")
	// Half of it arrived last time.
	if err := os.WriteFile(path+".part", body[:1000], 0o600); err != nil {
		t.Fatal(err)
	}
	last := 0.0
	if err := download(context.Background(), server.Client(), server.URL, path, func(at float64) { last = at }); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, body) {
		t.Fatalf("got %d bytes", len(got))
	}
	if len(asked) != 1 || asked[0] != "bytes=1000-" || last != 1 {
		t.Errorf("asked %q, ended at %v", asked, last)
	}
}

func TestDownloadGivesUpOnSilence(t *testing.T) {
	old := stall
	stall = 200 * time.Millisecond
	defer func() { stall = old }()
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.Write([]byte("start"))
		w.(http.Flusher).Flush()
		<-release
	}))
	defer server.Close()
	defer close(release)
	start := time.Now()
	path := filepath.Join(t.TempDir(), "f")
	if err := download(context.Background(), server.Client(), server.URL, path, func(float64) {}); err == nil {
		t.Fatal("a silent download succeeded")
	}
	if time.Since(start) > 3*time.Second {
		t.Error("waited too long")
	}
	// What arrived is kept to go on from.
	if got, _ := os.ReadFile(path + ".part"); string(got) != "start" {
		t.Errorf("kept %q", got)
	}
}

func TestMihomoReleases(t *testing.T) {
	t.Setenv("CAGE_DATA", t.TempDir())
	var packed bytes.Buffer
	z := gzip.NewWriter(&packed)
	z.Write([]byte("#!/bin/sh\necho 'Mihomo Meta v2.0.0 darwin arm64'\n"))
	z.Close()
	sum := sha256.Sum256(packed.Bytes())
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/file" {
			w.Write(packed.Bytes())
			return
		}
		asset := func(tag, digest string) string {
			return `{"name":"mihomo-darwin-arm64-` + tag + `.gz","browser_download_url":"` + server.URL + `/file","digest":"` + digest + `"}`
		}
		w.Write([]byte(`[{"tag_name":"alpha","prerelease":true,"assets":[` + asset("alpha", "sha256:00") + `]},
			{"tag_name":"v2.0.0","published_at":"2026-12-01T00:00:00Z","assets":[` + asset("v2.0.0", "sha256:"+hex.EncodeToString(sum[:])) + `]},
			{"tag_name":"v1.9.0","assets":[` + asset("v1.9.0", "") + `]}]`))
	}))
	defer server.Close()
	old := releasesURL
	releasesURL = server.URL + "/releases"
	defer func() { releasesURL = old }()
	list, err := Releases(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Version != "v2.0.0" {
		t.Fatalf("listed %+v", list)
	}
	wrong := list[0]
	wrong.SHA256 = strings.Repeat("0", 64)
	if err := DownloadMihomo(context.Background(), wrong, func(float64) {}); err == nil {
		t.Fatal("a file that does not match was put in use")
	}
	if err := DownloadMihomo(context.Background(), list[0], func(float64) {}); err != nil {
		t.Fatal(err)
	}
	if v, own := Mihomo(); v != "v2.0.0" || !own {
		t.Errorf("in use: %q %v", v, own)
	}
}

func TestImageSource(t *testing.T) {
	if s, err := imageSource(store.Settings{}); err != nil || !strings.HasPrefix(s.Folder, "https://cloud.debian.org/") {
		t.Errorf("usual: %+v %v", s, err)
	}
	s, err := imageSource(store.Settings{ImageSource: "custom", ImageURL: " https://m.example/debian/latest ", AptMirror: "http://m.example/"})
	if err != nil || s.Folder != "https://m.example/debian/latest/" || s.Apt != "http://m.example" {
		t.Errorf("custom: %+v %v", s, err)
	}
	for _, bad := range []store.Settings{
		{ImageSource: "custom"},
		{ImageSource: "custom", ImageURL: "ftp://x/y"},
		{ImageSource: "custom", ImageURL: "https://x/y", AptMirror: "https://x/$(reboot)"},
	} {
		if _, err := imageSource(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
