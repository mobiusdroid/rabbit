package internal

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// matches returns the sorted, unique first capture groups of pattern in text.
func matches(pattern, text string) []string {
	var found []string
	for _, m := range regexp.MustCompile(pattern).FindAllStringSubmatch(text, -1) {
		found = append(found, m[1])
	}
	slices.Sort(found)
	return slices.Compact(found)
}

// TestArchitectureMatchesCode checks the diagram and the code list the same parts.
func TestArchitectureMatchesCode(t *testing.T) {
	doc, err := os.ReadFile("../docs/ARCHITECTURE.md")
	if err != nil {
		t.Fatal(err)
	}
	diagrams := matches("(?s)```mermaid\n(.*?)```", string(doc))
	if len(diagrams) != 1 {
		t.Fatalf("found %d mermaid diagrams, want 1", len(diagrams))
	}
	diagram := diagrams[0]

	// The whole project is searched so that code in a new directory is not overlooked.
	var files []string
	err = filepath.WalkDir("..", func(path string, _ fs.DirEntry, err error) error {
		if filepath.Ext(path) == ".go" {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var source strings.Builder
	var functions []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		source.Write(content)
		parsed, err := parser.ParseFile(token.NewFileSet(), file, content, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range parsed.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok {
				name := fn.Name.Name
				if fn.Recv != nil {
					receiver := types.ExprString(fn.Recv.List[0].Type)
					name = strings.TrimPrefix(receiver, "*") + "." + name
				}
				functions = append(functions, name)
			}
		}
	}
	slices.Sort(functions)
	templates, err := filepath.Glob("templates/*.html")
	if err != nil {
		t.Fatal(err)
	}

	static, err := filepath.Glob("static/*")
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		kind           string
		code, diagrams []string
	}{
		{"functions", functions, matches(`"([\w.]+)\(\)"`, diagram)},
		{"routes", matches(`HandleFunc\("([^"]+)"`, source.String()), matches(`"(?:GET|POST) (/[^"]*)"`, diagram)},
		{"tables", matches(`CREATE TABLE IF NOT EXISTS (\w+)`, source.String()), matches(`"table (\w+)"`, diagram)},
		{"templates", templates, matches(`(templates/[\w.-]+)`, diagram)},
		{"static files", static, matches(`(static/[\w.-]+)`, diagram)},
	} {
		if len(tc.code) == 0 || !slices.Equal(tc.code, tc.diagrams) {
			t.Errorf("%s differ:\n  code:    %v\n  diagram: %v", tc.kind, tc.code, tc.diagrams)
		}
	}
}
