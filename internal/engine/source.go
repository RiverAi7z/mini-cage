package engine

// Where the system image comes from. A source is trusted: the list of sums
// that checks the image comes from it too.

import (
	"errors"
	"net/url"
	"slices"
	"strings"

	"minicage/internal/store"
)

// ImageSource is a place that carries Debian's cloud images.
type ImageSource struct {
	ID, Name string
	Folder   string // holds the image and SHA512SUMS
	Apt      string // a mirror of the packages to install with, "" for Debian's
}

// ImageSources are those offered; the user may name another.
var ImageSources = []ImageSource{
	{"", "Debian 官方", "https://cloud.debian.org/images/cloud/trixie/latest/", ""},
	{"nju", "南京大学", "https://mirrors.nju.edu.cn/debian-cdimage/cloud/trixie/latest/", "https://mirrors.nju.edu.cn"},
	{"acc", "瑞典 ACC", "https://ftp.acc.umu.se/images/cloud/trixie/latest/", ""},
}

// CustomSource is the ID of the user's own.
const CustomSource = "custom"

// plainURL accepts an http or https address that can go into a script as it is.
func plainURL(address string) (string, bool) {
	address = strings.TrimRight(strings.TrimSpace(address), "/")
	u, err := url.Parse(address)
	return address, err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" &&
		!strings.ContainsAny(address, " \t\n\"'`$#&\\;|")
}

// ValidAddress tells whether an address of the user's own can be used.
func ValidAddress(address string) bool {
	_, ok := plainURL(address)
	return ok
}

// KnownSource looks up one of ImageSources by its ID.
func KnownSource(id string) (ImageSource, bool) {
	i := slices.IndexFunc(ImageSources, func(s ImageSource) bool { return s.ID == id })
	if i < 0 {
		return ImageSource{}, false
	}
	return ImageSources[i], true
}

func imageSource(s store.Settings) (ImageSource, error) {
	if s.ImageSource != CustomSource {
		if source, ok := KnownSource(s.ImageSource); ok {
			return source, nil
		}
		return ImageSources[0], nil
	}
	folder, ok := plainURL(s.ImageURL)
	if !ok {
		return ImageSource{}, errors.New("自定义镜像地址无效")
	}
	source := ImageSource{ID: CustomSource, Folder: folder + "/"}
	if strings.TrimSpace(s.AptMirror) != "" {
		if source.Apt, ok = plainURL(s.AptMirror); !ok {
			return ImageSource{}, errors.New("自定义软件源地址无效")
		}
	}
	return source, nil
}
