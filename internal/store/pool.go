package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
)

// Node is a proxy of the pool, with what its last test found.
type Node struct {
	Proxy   string `json:"proxy"` // URL form
	Country string `json:"country,omitempty"`
	Latency int64  `json:"latency,omitempty"` // milliseconds
	Failed  string `json:"failed,omitempty"`
}

func poolFile() string { return filepath.Join(Root(), "proxies.json") }

func Pool() ([]Node, error) {
	raw, err := os.ReadFile(poolFile())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var nodes []Node
	return nodes, json.Unmarshal(raw, &nodes)
}

func SavePool(nodes []Node) error { return writeJSON(poolFile(), nodes) }

// Import adds the proxies the pool does not have yet.
func Import(proxies []string) (added, known int, err error) {
	nodes, err := Pool()
	if err != nil {
		return 0, 0, err
	}
	for _, p := range proxies {
		if slices.ContainsFunc(nodes, func(n Node) bool { return n.Proxy == p }) {
			known++
			continue
		}
		nodes = append(nodes, Node{Proxy: p})
		added++
	}
	return added, known, SavePool(nodes)
}
