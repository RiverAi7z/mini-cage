package engine

// Whether there is a newer Cage.

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
)

// DownloadPage is where the newest Cage is to be had.
const DownloadPage = "https://github.com/RiverAi7z/mini-cage/releases/latest"

var latestAddress = "https://api.github.com/repos/RiverAi7z/mini-cage/releases/latest"

// Latest is the version of the newest release.
func Latest(ctx context.Context) (string, error) {
	raw, err := text(ctx, downloader(), latestAddress)
	if err != nil {
		return "", err
	}
	var release struct {
		Tag string `json:"tag_name"`
	}
	if err := json.Unmarshal(raw, &release); err != nil {
		return "", err
	}
	return strings.TrimPrefix(release.Tag, "v"), nil
}

// Newer is the version of the newest release if it is after current, else "".
func Newer(ctx context.Context, current string) (string, error) {
	latest, err := Latest(ctx)
	if err != nil || !After(latest, current) {
		return "", err
	}
	return latest, nil
}

// After compares versions such as "0.10.1" number by number. One that is not
// numbers is after nothing.
func After(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(x), len(y)) {
		var m, n int
		var err error
		if i < len(x) {
			if m, err = strconv.Atoi(x[i]); err != nil {
				return false
			}
		}
		if i < len(y) {
			n, _ = strconv.Atoi(y[i])
		}
		if m != n {
			return m > n
		}
	}
	return false
}
