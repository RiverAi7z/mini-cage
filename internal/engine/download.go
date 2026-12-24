package engine

// Everything Cage fetches goes as the Mac does, through its proxy when it has
// one. A transfer that stops moving is given up, and what had arrived is kept
// to go on from.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// stall is how long a download may bring nothing before it is given up.
var stall = 30 * time.Second

// downloader returns a client for downloads.
func downloader() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ResponseHeaderTimeout = 20 * time.Second
	if system, ok := SystemProxy(); ok {
		u, _ := url.Parse(system.String())
		transport.Proxy = func(r *http.Request) (*url.URL, error) {
			if ip := net.ParseIP(r.URL.Hostname()); ip != nil && ip.IsLoopback() {
				return nil, nil
			}
			return u, nil
		}
	}
	return &http.Client{Transport: transport}
}

func request(ctx context.Context, address string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Cage")
	return req, nil
}

// errUnreachable is what a source that cannot be had reports.
var errUnreachable = errors.New("连不上下载源")

// text fetches a small document.
func text(ctx context.Context, client *http.Client, address string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, stall)
	defer cancel()
	req, err := request(ctx, address)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errUnreachable, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载失败: HTTP %d", res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, 4<<20))
}

// download brings address into path, going on from path+".part" where the
// source allows. report hears how far it is, from 0 to 1.
func download(ctx context.Context, client *http.Client, address, path string, report func(float64)) error {
	part := path + ".part"
	have := int64(0)
	if info, err := os.Stat(part); err == nil {
		have = info.Size()
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := request(ctx, address)
	if err != nil {
		return err
	}
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	quiet := time.AfterFunc(stall, cancel)
	defer quiet.Stop()
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", errUnreachable, err)
	}
	defer res.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	switch res.StatusCode {
	case http.StatusPartialContent:
	case http.StatusOK:
		have, flags = 0, os.O_CREATE|os.O_WRONLY|os.O_TRUNC
	case http.StatusRequestedRangeNotSatisfiable:
		// What is there is not a beginning of this file.
		os.Remove(part)
		return download(ctx, client, address, path, report)
	default:
		return fmt.Errorf("下载失败: HTTP %d", res.StatusCode)
	}
	f, err := os.OpenFile(part, flags, 0o600)
	if err != nil {
		return err
	}
	total := have + res.ContentLength
	body := &counting{Reader: res.Body, read: have, total: total, done: func(at float64) {
		quiet.Reset(stall)
		report(at)
	}}
	_, err = io.Copy(f, body)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("下载中断: %v", err)
	}
	return os.Rename(part, path)
}

// Release is a version of mihomo to be had.
type Release struct {
	Version     string
	Date        time.Time
	URL, SHA256 string
}

var releasesURL = "https://api.github.com/repos/MetaCubeX/mihomo/releases?per_page=15"

// Releases lists the versions of mihomo for this Mac, newest first.
func Releases(ctx context.Context) ([]Release, error) {
	raw, err := text(ctx, downloader(), releasesURL)
	if err != nil {
		if strings.Contains(err.Error(), "HTTP 403") || strings.Contains(err.Error(), "HTTP 429") {
			return nil, errors.New("GitHub 限制了请求，稍后再试")
		}
		return nil, err
	}
	var listed []struct {
		Tag        string    `json:"tag_name"`
		Prerelease bool      `json:"prerelease"`
		Published  time.Time `json:"published_at"`
		Assets     []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		return nil, errors.New("版本列表无法识别")
	}
	var releases []Release
	for _, r := range listed {
		for _, a := range r.Assets {
			sum, ok := strings.CutPrefix(a.Digest, "sha256:")
			// Only what can be checked after it arrives.
			if !r.Prerelease && ok && a.Name == "mihomo-darwin-arm64-"+r.Tag+".gz" {
				releases = append(releases, Release{r.Tag, r.Published, a.URL, sum})
			}
		}
	}
	return releases, nil
}

// DownloadMihomo fetches a release, checks it, and puts it in use.
func DownloadMihomo(ctx context.Context, r Release, report func(float64)) error {
	dir := filepath.Dir(ownMihomo())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Named by its sum: a half of another version is never gone on from.
	file := filepath.Join(dir, "download-"+r.SHA256[:min(16, len(r.SHA256))]+".gz")
	if err := download(ctx, downloader(), r.URL, file, report); err != nil {
		return err
	}
	defer os.Remove(file)
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != r.SHA256 {
		return errors.New("下载的文件校验不通过")
	}
	return InstallMihomo(file)
}
