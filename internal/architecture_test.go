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

// differences returns sorted items missing from either named inventory.
func differences(leftName string, left architecture, rightName string, right architecture) []string {
	var diff []string
	for item := range left {
		if !right[item] {
			diff = append(diff, "missing from "+rightName+": "+item)
		}
	}
	for item := range right {
		if !left[item] {
			diff = append(diff, "missing from "+leftName+": "+item)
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
	goLink         = regexp.MustCompile(`\]\(\.\./([^()]+\.go)\)`)
)

// diagramFacts reads the single Mermaid flowchart in doc, resolving grouped
// edges by node ID. It returns an error for ambiguous or unrecognized lines.
func diagramFacts(doc string) (architecture, error) {
	blocks := mermaidBlock.FindAllStringSubmatch(doc, -1)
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
			if callable(from) && callable(to) {
				facts[from+" -> "+to] = true
			}
		}
	}
	return facts, nil
}

// callable reports whether label names a function or an HTTP route.
func callable(label string) bool {
	return strings.HasSuffix(label, "()") || routeLabel.MatchString(label)
}

// projectFiles lists assets under dirs in root, or project Go files when dirs
// is empty. Walk errors fail t.
func projectFiles(t *testing.T, root fs.FS, dirs ...string) architecture {
	t.Helper()
	files := architecture{}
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
				files[path] = true
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return files
}

// sourceFunctions parses the production files under root, keyed by their
// diagram labels. Receiver names distinguish methods with the same name.
func sourceFunctions(t *testing.T, root fs.FS, files architecture) map[string]*ast.FuncDecl {
	t.Helper()
	funcs := map[string]*ast.FuncDecl{}
	for path := range files {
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

// routePatterns returns the diagram labels for path. For path-only registrations,
// the handler's form helper determines which requests the app supports.
func routePatterns(t *testing.T, path string, handler *ast.FuncDecl) []string {
	t.Helper()
	if !strings.HasPrefix(path, "/") {
		return []string{path}
	}
	var checksMethod, post, edit bool
	for node := range ast.Preorder(handler.Body) {
		switch n := node.(type) {
		case *ast.CallExpr:
			switch types.ExprString(n.Fun) {
			case "parsePostForm":
				return []string{"POST " + path}
			case "parseEditForm":
				edit = true
			}
		case *ast.SelectorExpr:
			checksMethod = checksMethod || n.Sel.Name == "Method"
			post = post || types.ExprString(n) == "http.MethodPost"
		}
	}
	if edit && checksMethod && post {
		return []string{"GET " + path, "POST " + path}
	}
	if edit || checksMethod {
		t.Fatalf("%s: use an explicit method in the route pattern", handler.Name)
	}
	return []string{"GET " + path}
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
			for _, route := range routePatterns(t, path, funcs[handler]) {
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

// TestArchitectureMatchesCode compares the file map and diagram with the
// project sources, embedded files and initialized database in both directions.
func TestArchitectureMatchesCode(t *testing.T) {
	data, err := os.ReadFile("../docs/ARCHITECTURE.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := strings.ReplaceAll(string(data), "\r\n", "\n")
	diagram, err := diagramFacts(doc)
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(doc, "## Go file map\n")
	if !ok {
		t.Fatal("missing Go file map")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	documented := architecture{}
	for _, link := range goLink.FindAllStringSubmatch(section, -1) {
		documented[link[1]] = true
	}
	root := os.DirFS("..")
	paths := projectFiles(t, root)
	for _, diff := range differences("code", paths, "Go file map", documented) {
		t.Error(diff)
	}

	code := goFacts(t, sourceFunctions(t, root, paths))
	files := projectFiles(t, os.DirFS("."), "templates", "static")
	embedded := projectFiles(t, assets, "templates", "static")
	for _, diff := range differences("disk", files, "embedded assets", embedded) {
		t.Error(diff)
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
	for _, diff := range differences("code", code, "diagram", diagram) {
		t.Error(diff)
	}
}
