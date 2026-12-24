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
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/netproxy"
)

// stall is how long a download may bring nothing before it is given up.
var stall = 30 * time.Second

// downloader returns a client for downloads.
func downloader() *http.Client {
	transport := netproxy.Transport().Clone()
	transport.ResponseHeaderTimeout = 20 * time.Second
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

// ErrUnreachable is what a source that cannot be had reports.
var ErrUnreachable = errors.New("连不上下载源")

// httpStatus is a source's refusal.
type httpStatus int

func (s httpStatus) Error() string { return fmt.Sprintf("下载失败: HTTP %d", int(s)) }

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
		return nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, httpStatus(res.StatusCode)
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
		return fmt.Errorf("%w: %v", ErrUnreachable, err)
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
		return httpStatus(res.StatusCode)
	}
	f, err := os.OpenFile(part, flags, 0o600)
	if err != nil {
		return err
	}
	total := have + res.ContentLength
	body := &counting{Reader: res.Body, read: have, done: func(read int64) {
		quiet.Reset(stall)
		// A source may not say how much is coming.
		if res.ContentLength > 0 {
			report(float64(read) / float64(total))
		}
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

// counting tells done how much has been read so far.
type counting struct {
	io.Reader
	read int64
	done func(read int64)
}

func (c *counting) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.read += int64(n)
	c.done(c.read)
	return n, err
}

// fileSum is the hash of a file, in hex.
func fileSum(path string, h hash.Hash) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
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
		var refused httpStatus
		if errors.As(err, &refused) && (refused == http.StatusForbidden || refused == http.StatusTooManyRequests) {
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
	sum, err := fileSum(file, sha256.New())
	if err != nil {
		return err
	}
	if sum != r.SHA256 {
		return errors.New("下载的文件校验不通过")
	}
	return InstallMihomo(file)
}
