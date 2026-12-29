package internal

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// TestArchitectureDrift checks both directions using a small independent Go and Mermaid fixture.
func TestArchitectureDrift(t *testing.T) {
	root := fstest.MapFS{
		"internal/routes.go": {Data: []byte(`package sample
			func (a *App) routes() {
				// mux.HandleFunc("/obsolete", a.edit)
				mux.HandleFunc(
					"/edit",
					a.edit,
				)
				mux.HandleFunc("DELETE /item", a.remove)
				mux.HandleFunc("/add", a.add)
			}
			func (a *App) edit(req *http.Request) {
				id := parseEditForm(w, req, "Item")
				if id == 0 || req.Method != http.MethodPost { return }
				a.remove()
			}
			func (a *App) add() { valid := parsePostForm(w, req); if !valid { return } }
			func (a *App) remove() {}
		`)},
		"ignored_test.go":           {Data: []byte("package sample; func helper() {}")},
		"vendor/library/library.go": {Data: []byte("package library; func helper() {}")},
		".git/ignored.go":           {},
		"templates/forms/item.html": {},
		"static/icons/item.svg":     {},
	}
	code := goFacts(t, sourceFunctions(t, root, projectFiles(t, root)))
	maps.Copy(code, projectFiles(t, root, "templates", "static"))
	const body = `flowchart TD
routes["App.routes()"] --> get["GET /edit"]
routes --> post["POST /edit"]
routes --> del["DELETE /item"]
routes --> add["POST /add"]
add --> save["App.add()"]
get & post --> edit["App.edit()"]
del --> remove["App.remove()"]
edit -- "save" --> remove
edit --> form["templates/forms/item.html"]
form --> icon["static/icons/item.svg"]
`
	for _, tc := range []struct{ name, old, replacement, want string }{
		{"match", "", "", ""},
		{"changed method", "GET /edit", "PUT /edit", "missing from diagram: GET /edit"},
		{"extra method", "GET /edit", "PUT /edit", "missing from code: PUT /edit"},
		{"wrong handler", "del --> remove", "del --> edit\nedit --> remove", "missing from diagram: DELETE /item -> App.remove()"},
		{"missing call", "edit -- \"save\" --> remove", "", "missing from diagram: App.edit() -> App.remove()"},
		{"stale call", "edit -- \"save\" --> remove", "remove --> edit", "missing from code: App.remove() -> App.edit()"},
		{"missing nested template", "forms/item.html", "forms/other.html", "missing from diagram: templates/forms/item.html"},
		{"stale nested asset", "icons/item.svg", "icons/old.svg", "missing from code: static/icons/old.svg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := "```mermaid\n" + strings.Replace(body, tc.old, tc.replacement, 1) + "```\n"
			diagram, err := diagramFacts(doc)
			if err != nil {
				t.Fatal(err)
			}
			diff := differences("code", code, "diagram", diagram)
			if tc.want == "" && len(diff) != 0 || tc.want != "" && !slices.Contains(diff, tc.want) {
				t.Errorf("got %v, want %q", diff, tc.want)
			}
		})
	}
}

// TestArchitectureRejectsAmbiguity checks malformed diagrams cannot silently drop relationships.
func TestArchitectureRejectsAmbiguity(t *testing.T) {
	const block = "```mermaid\nflowchart TD\na[\"a()\"] --> b[\"b()\"]\n```\n"
	for _, doc := range []string{
		block + block,
		strings.Replace(block, "b[", "a[", 1),
		strings.Replace(block, "b()", "a()", 1),
		strings.Replace(block, `b["b()"]`, "unknown", 1),
	} {
		if _, err := diagramFacts(doc); err == nil {
			t.Errorf("accepted ambiguous diagram %q", doc)
		}
	}
}
