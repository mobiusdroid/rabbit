package internal

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// architecture holds node labels and directed relationships as comparable facts.
type architecture map[string]bool

// differences returns a sorted list of missing and stale diagram facts relative to code.
func (code architecture) differences(diagram architecture) []string {
	var diff []string
	for item := range code {
		if !diagram[item] {
			diff = append(diff, "missing from diagram: "+item)
		}
	}
	for item := range diagram {
		if !code[item] {
			diff = append(diff, "missing from code: "+item)
		}
	}
	slices.Sort(diff)
	return diff
}

var (
	mermaidBlock   = regexp.MustCompile("(?ms)^```mermaid\\n(.*?)^```[ \\t]*$")
	nodeDefinition = regexp.MustCompile(`(\w+)\[\(?"([^"]+)"\)?\]`)
	arrow          = regexp.MustCompile(`\s+(?:-- "[^"]+" )?-->\s+`)
	routeLabel     = regexp.MustCompile(`^[A-Z]+ /\S*$`)
)

// diagramFacts reads the single Mermaid flowchart in doc, resolving grouped
// edges by node ID. It returns an error for ambiguous or unrecognized lines.
func diagramFacts(doc string) (architecture, error) {
	blocks := mermaidBlock.FindAllStringSubmatch(strings.ReplaceAll(doc, "\r\n", "\n"), -1)
	if len(blocks) != 1 {
		return nil, fmt.Errorf("found %d mermaid diagrams, want 1", len(blocks))
	}
	body := regexp.MustCompile(`(?m)^[ \t]*%%.*$`).ReplaceAllString(blocks[0][1], "")
	facts := architecture{}
	labels := map[string]string{}
	for _, match := range nodeDefinition.FindAllStringSubmatch(body, -1) {
		id, label := match[1], match[2]
		if labels[id] != "" || facts[label] {
			return nil, fmt.Errorf("duplicate node %s (%s)", id, label)
		}
		labels[id], facts[label] = label, true
	}

	for line := range strings.SplitSeq(nodeDefinition.ReplaceAllString(body, "$1"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line == "flowchart TD" {
			continue
		}
		ends := arrow.Split(line, -1)
		if len(ends) != 2 {
			return nil, fmt.Errorf("unsupported architecture line %q", line)
		}
		for _, id := range strings.Split(ends[0], "&") {
			from, to := labels[strings.TrimSpace(id)], labels[ends[1]]
			if from == "" || to == "" {
				return nil, fmt.Errorf("undefined node in %q", line)
			}
			// Table usage and template links describe data flow, not Go calls.
			if (strings.HasSuffix(from, "()") || routeLabel.MatchString(from)) &&
				(strings.HasSuffix(to, "()") || routeLabel.MatchString(to)) {
				facts[from+" -> "+to] = true
			}
		}
	}
	return facts, nil
}

// goFiles returns project Go source and test paths under root, excluding
// dependencies, hidden directories and test fixtures.
func goFiles(t *testing.T, root fs.FS) architecture {
	t.Helper()
	files := architecture{}
	err := fs.WalkDir(root, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != "." && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "vendor" || entry.Name() == "testdata") {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") {
			files[path] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// sourceFunctions returns production declarations under root keyed by their
// diagram labels. Receiver names distinguish methods with the same name.
func sourceFunctions(t *testing.T, root fs.FS) map[string]*ast.FuncDecl {
	t.Helper()
	funcs := map[string]*ast.FuncDecl{}
	for path := range goFiles(t, root) {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		src, err := fs.ReadFile(root, path)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			name := fn.Name.Name + "()"
			if fn.Recv != nil {
				name = strings.TrimPrefix(types.ExprString(fn.Recv.List[0].Type), "*") + "." + name
			}
			if funcs[name] != nil {
				t.Fatalf("%s: ambiguous function label %s", path, name)
			}
			funcs[name] = fn
		}
	}
	return funcs
}

// routeMethods returns the supported methods for a path-only registration.
// Non-POST requests either redirect away from a write or render the edit page.
func routeMethods(t *testing.T, fn *ast.FuncDecl) []string {
	t.Helper()
	for _, stmt := range fn.Body.List {
		branch, ok := stmt.(*ast.IfStmt)
		if !ok {
			continue
		}
		if guard, ok := branch.Cond.(*ast.UnaryExpr); ok && guard.Op == token.NOT {
			if call, ok := guard.X.(*ast.CallExpr); ok && types.ExprString(call.Fun) == "parsePostForm" {
				return []string{"POST"}
			}
		}
		cond, ok := branch.Cond.(*ast.BinaryExpr)
		if ok && cond.Op == token.NEQ && strings.HasSuffix(types.ExprString(cond.X), ".Method") && types.ExprString(cond.Y) == "http.MethodPost" {
			return []string{"GET", "POST"}
		}
	}
	for node := range ast.Preorder(fn.Body) {
		if field, ok := node.(*ast.SelectorExpr); ok && field.Sel.Name == "Method" {
			t.Fatalf("%s: unknown method guard, use an explicit method in the route pattern", fn.Name)
		}
	}
	return []string{"GET"}
}

// goFacts returns the functions, direct calls and route bindings in funcs.
// Unsupported registrations fail the test instead of silently dropping a route.
func goFacts(t *testing.T, funcs map[string]*ast.FuncDecl) architecture {
	t.Helper()
	facts := architecture{}
	for name, fn := range funcs {
		facts[name] = true
		for node := range ast.Preorder(fn.Body) {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				continue
			}
			target := types.ExprString(call.Fun)
			callee := functionLabel(target, fn)
			if funcs[callee] != nil {
				facts[name+" -> "+callee] = true
			}
			if !strings.HasSuffix(target, ".HandleFunc") && !strings.HasSuffix(target, ".Handle") {
				continue
			}
			if len(call.Args) != 2 {
				t.Fatalf("%s: unsupported registration %s", name, types.ExprString(call))
			}
			path, err := strconv.Unquote(types.ExprString(call.Args[0]))
			handler := functionLabel(types.ExprString(call.Args[1]), fn)
			if err != nil || funcs[handler] == nil {
				t.Fatalf("%s: expected a literal pattern and named handler in %s", name, types.ExprString(call))
			}
			patterns := []string{path}
			if strings.HasPrefix(path, "/") {
				patterns = nil
				for _, method := range routeMethods(t, funcs[handler]) {
					patterns = append(patterns, method+" "+path)
				}
			}
			for _, route := range patterns {
				if !routeLabel.MatchString(route) || facts[route] {
					t.Fatalf("invalid or duplicate route %q", route)
				}
				facts[route] = true
				facts[name+" -> "+route] = true
				facts[route+" -> "+handler] = true
			}
		}
	}
	return facts
}

// functionLabel maps a call target in caller to the function or method label in the diagram.
func functionLabel(target string, caller *ast.FuncDecl) string {
	if caller.Recv != nil {
		recv := caller.Recv.List[0]
		if len(recv.Names) > 0 && strings.HasPrefix(target, recv.Names[0].Name+".") {
			target = strings.TrimPrefix(types.ExprString(recv.Type), "*") + "." + strings.SplitN(target, ".", 2)[1]
		}
	}
	if strings.HasPrefix(target, "app.") {
		target = "App." + strings.TrimPrefix(target, "app.")
	}
	return strings.TrimPrefix(target, "internal.") + "()"
}

// assetFacts returns all template and static files in root, including subdirectories.
func assetFacts(t *testing.T, root fs.FS) architecture {
	t.Helper()
	files := architecture{}
	for _, dir := range []string{"templates", "static"} {
		err := fs.WalkDir(root, dir, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				files[path] = true
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return files
}

// TestArchitectureMatchesCode checks the documented architecture against production
// Go declarations, the initialized SQLite schema and the files shipped in the binary.
func TestArchitectureMatchesCode(t *testing.T) {
	doc, err := os.ReadFile("../docs/ARCHITECTURE.md")
	if err != nil {
		t.Fatal(err)
	}
	diagram, err := diagramFacts(string(doc))
	if err != nil {
		t.Fatal(err)
	}
	code := goFacts(t, sourceFunctions(t, os.DirFS("..")))
	files := assetFacts(t, os.DirFS("."))
	embedded := assetFacts(t, assets)
	if !maps.Equal(files, embedded) {
		t.Errorf("asset paths differ: disk %v, embedded %v", slices.Sorted(maps.Keys(files)), slices.Sorted(maps.Keys(embedded)))
	}
	maps.Copy(code, files)

	app := newTestApp(t)
	rows, err := app.db.Query("SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT GLOB 'sqlite_*'")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			t.Fatal(err)
		}
		code["table "+table] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, diff := range code.differences(diagram) {
		t.Error(diff)
	}
}

// TestArchitectureFileMap checks the documented file links against both production and test files.
func TestArchitectureFileMap(t *testing.T) {
	doc, err := os.ReadFile("../docs/ARCHITECTURE.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(strings.ReplaceAll(string(doc), "\r\n", "\n"), "## Go file map\n")
	if !ok {
		t.Fatal("missing Go file map")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	links := regexp.MustCompile(`\]\(\.\./([^()]+\.go)\)`)
	documented := architecture{}
	for _, link := range links.FindAllStringSubmatch(section, -1) {
		documented[link[1]] = true
	}
	for _, diff := range goFiles(t, os.DirFS("..")).differences(documented) {
		t.Error(strings.Replace(diff, "missing from diagram:", "missing from Go file map:", 1))
	}
}
