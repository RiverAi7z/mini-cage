package store

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type Settings struct {
	// Language of the interface: "zh", "en", or "" for the Mac's.
	Language string `json:"language,omitempty"`
	// Appearance: "light", "dark", or "" for the Mac's.
	Appearance string `json:"appearance,omitempty"`
	// The size of every environment's machine; 0 for the usual.
	CPUs   int `json:"cpus,omitempty"`
	Memory int `json:"memoryGB,omitempty"`
	// Patience is how many seconds without an answer pause an environment.
	Patience int `json:"patienceSeconds,omitempty"`
	// Where the system image comes from: the ID of a known source, or
	// "custom" with the two addresses below.
	ImageSource string `json:"imageSource,omitempty"`
	ImageURL    string `json:"imageURL,omitempty"`
	AptMirror   string `json:"aptMirror,omitempty"`
}

// What a setting left at 0 means.
const (
	DefaultCPUs     = 4
	DefaultMemory   = 4
	DefaultPatience = 4
)

// Filled returns s with the usual in place of what is not set.
func (s Settings) Filled() Settings {
	if s.CPUs <= 0 {
		s.CPUs = DefaultCPUs
	}
	if s.Memory <= 0 {
		s.Memory = DefaultMemory
	}
	if s.Patience <= 0 {
		s.Patience = DefaultPatience
	}
	return s
}

func settingsFile() string { return filepath.Join(Root(), "settings.json") }

func LoadSettings() Settings {
	var s Settings
	if raw, err := os.ReadFile(settingsFile()); err == nil {
		json.Unmarshal(raw, &s)
	}
	return s
}

func SaveSettings(s Settings) error { return writeJSON(settingsFile(), s) }

// Language is the language to show: "zh" or "en".
func Language() string {
	if chosen := LoadSettings().Language; chosen == "zh" || chosen == "en" {
		return chosen
	}
	// A property list such as ( "zh-Hans-CN", "en-CN" ): the first counts.
	out, _ := exec.Command("/usr/bin/defaults", "read", "-g", "AppleLanguages").Output()
	for _, line := range strings.Split(string(out), "\n") {
		if first := strings.Trim(line, ` ",()`); first != "" {
			if strings.HasPrefix(first, "zh") {
				return "zh"
			}
			break
		}
	}
	return "en"
}
