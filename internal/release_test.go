package internal

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestReleaseDocumentation packages a stand-in binary with the release script
// and checks the extracted files and links in both archive formats.
func TestReleaseDocumentation(t *testing.T) {
	for _, tool := range []string{"bash", "tar", "zip", "unzip"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("release packaging requires %s", tool)
		}
	}
	for _, tc := range []struct{ name, exe, ext string }{
		{"rabbit_test_linux_amd64", "rabbit", ".tar.gz"},
		{"rabbit_test_windows_arm64", "rabbit.exe", ".zip"},
	} {
		t.Run(tc.ext, func(t *testing.T) {
			root := t.TempDir()
			stage := filepath.Join(root, "build", tc.name)
			if err := os.MkdirAll(stage, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(stage, tc.exe), []byte("test binary"), 0755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", ".github/scripts/package-release.sh", stage, root)
			cmd.Dir = ".."
			cmd.Env = append(os.Environ(), "GITHUB_REPOSITORY=example/rabbit", "GITHUB_SHA=test-commit")
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("package: %v: %s", err, output)
			}
			archive := filepath.Join(root, tc.name+tc.ext)
			unpack := exec.Command("tar", "-xzf", archive, "-C", root)
			if tc.ext == ".zip" {
				unpack = exec.Command("unzip", "-q", archive, "-d", root)
			}
			if output, err := unpack.CombinedOutput(); err != nil {
				t.Fatalf("extract: %v: %s", err, output)
			}
			dir := filepath.Join(root, tc.name)
			for _, file := range []string{tc.exe, "README.md", "LICENSE", "CHANGELOG.md", "go.mod", "docs/rabbit.png", "docs/ARCHITECTURE.md", "docs/DEVELOPMENT.md"} {
				data, err := os.ReadFile(filepath.Join(dir, file))
				if err != nil {
					t.Error(err)
					continue
				}
				if file == tc.exe {
					if string(data) != "test binary" {
						t.Error("binary changed")
					}
					continue
				}
				source, err := os.ReadFile(filepath.Join("..", file))
				if err != nil {
					t.Fatal(err)
				}
				if strings.HasSuffix(file, ".md") {
					checkReleaseLinks(t, dir, file, data)
					data = bytes.ReplaceAll(data, []byte("https://github.com/example/rabbit/blob/test-commit/"), []byte("../"))
				}
				if !bytes.Equal(data, source) {
					t.Errorf("unexpected contents in %s", file)
				}
			}
		})
	}
}

// checkReleaseLinks verifies that Markdown links and images in file resolve
// inside the extracted root or to a real source file at the release revision.
func checkReleaseLinks(t *testing.T, root, file string, data []byte) {
	t.Helper()
	for _, match := range regexp.MustCompile(`\]\(([^)]+)\)`).FindAllSubmatch(data, -1) {
		link, _, _ := strings.Cut(string(match[1]), "#")
		if link == "" {
			continue
		}
		path := filepath.Join(filepath.Dir(file), link)
		base := root
		if source, ok := strings.CutPrefix(link, "https://github.com/example/rabbit/blob/test-commit/"); ok {
			base, path = "..", source
		} else if strings.Contains(link, "://") {
			continue
		}
		if !filepath.IsLocal(path) {
			t.Errorf("%s links outside archive: %s", file, link)
			continue
		}
		if _, err := os.Stat(filepath.Join(base, path)); err != nil {
			t.Errorf("%s: broken link %s: %v", file, link, err)
		}
	}
}
