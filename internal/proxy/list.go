package proxy

import "strings"

// ParseList reads one proxy a line, skipping blank lines and # comments.
// scheme applies to lines that name none. bad holds the lines not understood.
func ParseList(text, scheme string) (list []Proxy, bad []string) {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if p, err := Parse(line, scheme); err == nil {
			list = append(list, p)
		} else {
			bad = append(bad, line)
		}
	}
	return list, bad
}
