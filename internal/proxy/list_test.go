package proxy

import (
	"slices"
	"testing"
)

func TestParseList(t *testing.T) {
	list, bad := ParseList("\ufeff# pool\r\ngate.example.net:7000:alice:secret\r\n\r\n  http://bob:pw@10.0.0.2:8080  \nnonsense\n", "socks5")
	var got []string
	for _, p := range list {
		got = append(got, p.String())
	}
	want := []string{"socks5://alice:secret@gate.example.net:7000", "http://bob:pw@10.0.0.2:8080"}
	if !slices.Equal(got, want) || !slices.Equal(bad, []string{"nonsense"}) {
		t.Fatalf("got %q, bad %q", got, bad)
	}
}
