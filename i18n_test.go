package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// Every Chinese string of the program has its English: what the interface
// says, and what the engine and the rest report to it.
func TestEveryMessageTranslates(t *testing.T) {
	// Languages go by their own names.
	own := map[string]bool{"简体中文": true, "繁體中文（台灣）": true, "繁體中文（香港）": true, "日本語": true}
	chinese := func(s string) bool {
		return strings.ContainsFunc(s, func(r rune) bool { return unicode.Is(unicode.Han, r) })
	}
	files := []string{}
	for _, dir := range []string{".", "internal"} {
		filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() && path != "." && dir == "." {
				return fs.SkipDir
			}
			if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") && path != "i18n.go" {
				files = append(files, path)
			}
			return nil
		})
	}
	if len(files) < 10 {
		t.Fatalf("looked at %q only", files)
	}
	for _, file := range files {
		at := token.NewFileSet()
		tree, err := parser.ParseFile(at, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(tree, func(n ast.Node) bool {
			literal, ok := n.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			message, _ := strconv.Unquote(literal.Value)
			// As trMessage takes it apart.
			for _, part := range strings.Split(message, ": ") {
				what, _, _ := strings.Cut(part, " (")
				if _, ok := translations[what]; !ok && chinese(what) && !own[what] {
					t.Errorf("%s: no English for %q", at.Position(literal.Pos()), what)
				}
			}
			return true
		})
	}
}

func TestTranslatedMessage(t *testing.T) {
	english = true
	defer func() { english = false }()
	for from, want := range map[string]string{
		"代理连接失败: 代理拒绝连接 (HTTP 502)": "Cannot connect through the proxy: The proxy refused the connection (HTTP 502)",
		"下载失败: HTTP 500":            "Download failed: HTTP 500",
	} {
		if got := trMessage(from); got != want {
			t.Errorf("%q: got %q", from, got)
		}
	}
}
