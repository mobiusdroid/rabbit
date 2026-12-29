package internal

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// projectFiles lists assets under dirs in root, or project Go files when dirs
// is empty. Walk errors fail t.
func projectFiles(t *testing.T, root fs.FS, dirs ...string) []string {
	t.Helper()
	var files []string
	goOnly := len(dirs) == 0
	if goOnly {
		dirs = []string{"."}
	}
	for _, dir := range dirs {
		err := fs.WalkDir(root, dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				name := entry.Name()
				if goOnly && path != "." && (strings.HasPrefix(name, ".") || name == "vendor" || name == "testdata") {
					return fs.SkipDir
				}
			} else if !goOnly || strings.HasSuffix(path, ".go") {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return files
}

// checkInventory reports missing, stale and duplicate names in the given section to t.
func checkInventory(t *testing.T, section string, actual, documented []string) {
	t.Helper()
	for _, item := range actual {
		if !slices.Contains(documented, item) {
			t.Errorf("%s is missing %q", section, item)
		}
	}
	for i, item := range documented {
		if !slices.Contains(actual, item) {
			t.Errorf("%s contains unknown %q", section, item)
		} else if slices.Contains(documented[:i], item) {
			t.Errorf("%s repeats %q", section, item)
		}
	}
}

// componentFiles returns the source paths grouped in the Mermaid diagram in doc.
// It fails t for ambiguous definitions or arrows referencing unknown components.
func componentFiles(t *testing.T, doc string) []string {
	t.Helper()
	blocks := regexp.MustCompile("(?ms)^```mermaid\nflowchart TD\n(.*?)^```[ \t]*$").FindAllStringSubmatch(doc, -1)
	if len(blocks) != 1 {
		t.Fatalf("expected one component diagram, found %d", len(blocks))
	}
	node := regexp.MustCompile(`^(\w+)\["[^"]+<br/>([^"]+)"\]$`)
	known := map[string]bool{}
	var files []string
	for line := range strings.SplitSeq(blocks[0][1], "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if m := node.FindStringSubmatch(line); m != nil {
			if known[m[1]] {
				t.Errorf("duplicate component %s", m[1])
			}
			known[m[1]] = true
			files = append(files, strings.Split(m[2], ", ")...)
			continue
		}
		from, to, ok := strings.Cut(line, " --> ")
		if !ok || !known[from] || !known[to] {
			t.Errorf("invalid component diagram line %q", line)
		}
	}
	return files
}

// routePatterns returns the literal HTTP patterns registered in path, failing t for
// dynamic registrations. Parsing Go excludes comments and handles multiline calls.
func routePatterns(t *testing.T, path string) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "../"+path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var patterns []string
	for node := range ast.Preorder(file) {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			continue
		}
		fn, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || (fn.Sel.Name != "HandleFunc" && fn.Sel.Name != "Handle") {
			continue
		}
		if len(call.Args) != 2 {
			t.Fatalf("%s: unexpected route registration", path)
		}
		literal, ok := call.Args[0].(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING {
			t.Fatalf("%s: expected a literal route pattern", path)
		}
		pattern, err := strconv.Unquote(literal.Value)
		if err != nil {
			t.Fatal(err)
		}
		patterns = append(patterns, pattern)
	}
	return patterns
}

// TestArchitectureMatchesCode checks the file map, components and runtime inventory in both directions.
func TestArchitectureMatchesCode(t *testing.T) {
	data, err := os.ReadFile("../docs/ARCHITECTURE.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := strings.ReplaceAll(string(data), "\r\n", "\n")
	_, fileMap, _ := strings.Cut(doc, "## Go file map\n")
	fileMap, _, _ = strings.Cut(fileMap, "\n## ")
	var links []string
	for _, m := range regexp.MustCompile(`\]\(\.\./([^()]+\.go)\)`).FindAllStringSubmatch(fileMap, -1) {
		links = append(links, m[1])
	}
	paths := projectFiles(t, os.DirFS(".."))
	checkInventory(t, "Go file map", paths, links)

	resources := projectFiles(t, os.DirFS("."), "templates", "static")
	checkInventory(t, "embedded assets", resources, projectFiles(t, assets, "templates", "static"))
	var sources []string
	for _, path := range paths {
		if !strings.HasSuffix(path, "_test.go") {
			sources = append(sources, strings.TrimPrefix(path, "internal/"))
			resources = append(resources, routePatterns(t, path)...)
		}
	}
	checkInventory(t, "component diagram", sources, componentFiles(t, doc))

	rows, err := newTestApp(t).db.Query("SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT GLOB 'sqlite_*'")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			t.Fatal(err)
		}
		resources = append(resources, table)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	_, inventory, _ := strings.Cut(doc, "## Runtime inventory\n")
	inventory, _, _ = strings.Cut(inventory, "\n## ")
	var names []string
	for _, m := range regexp.MustCompile("`([^`]+)`").FindAllStringSubmatch(inventory, -1) {
		names = append(names, m[1])
	}
	checkInventory(t, "runtime inventory", resources, names)
}
