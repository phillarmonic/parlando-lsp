package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testDocsGlossary = "---\ndescription: Terms\n---\n\n# Glossary\n\n## Parlando\n\nThe Go toolkit.\n\n## Or-type\n\nA union `A | B`.\n"

func writeFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		fullPath := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(fullPath, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	return root
}

func navConfig(pages ...string) string {
	var b strings.Builder
	b.WriteString("[project]\nsite_name = \"Fixture\"\nnav = [\n")
	for i, page := range pages {
		fmt.Fprintf(&b, "  { \"Page %d\" = %q },\n", i, page)
	}
	b.WriteString("]\n")
	return b.String()
}

func validSiteFiles() map[string]string {
	return map[string]string{
		"docs/index.md":    "# Home\n\n[Glossary](glossary.md)\n",
		"docs/glossary.md": testDocsGlossary,
		"zensical.toml":    navConfig("index.md", "glossary.md"),
	}
}

func TestRepositoryDocsPass(t *testing.T) {
	repoRoot := filepath.Join("..", "..")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-root", repoRoot}, &stdout, &stderr); code != 0 {
		t.Fatalf("run exit = %d, stdout = %s, stderr = %s", code, stdout.String(), stderr.String())
	}
}

func TestCatchesMissingPinnedPage(t *testing.T) {
	files := validSiteFiles()
	files["zensical.toml"] = navConfig("index.md", "glossary.md", "missing.md")
	root := writeFixture(t, files)
	stdout, stderr, code := runFixture(t, root)
	if code != 1 {
		t.Fatalf("exit = %d, stdout = %s, stderr = %s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "pinned page docs/missing.md does not exist") {
		t.Fatalf("stderr = %s", stderr)
	}
}

func TestCatchesUnpinnedPage(t *testing.T) {
	files := validSiteFiles()
	files["docs/orphan.md"] = "# Orphan\n"
	root := writeFixture(t, files)
	stdout, stderr, code := runFixture(t, root)
	if code != 1 {
		t.Fatalf("exit = %d, stdout = %s, stderr = %s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "page docs/orphan.md is not pinned") {
		t.Fatalf("stderr = %s", stderr)
	}
}

func TestCatchesBrokenInternalLink(t *testing.T) {
	files := validSiteFiles()
	files["docs/index.md"] = "# Home\n\n[Missing](missing.md)\n\n[External](https://example.com)\n\n[Top](#home)\n"
	root := writeFixture(t, files)
	stdout, stderr, code := runFixture(t, root)
	if code != 1 {
		t.Fatalf("exit = %d, stdout = %s, stderr = %s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "broken internal link in docs/index.md: missing.md") {
		t.Fatalf("stderr = %s", stderr)
	}
	if strings.Contains(stderr, "example.com") || strings.Contains(stderr, "#home") {
		t.Fatalf("external or anchor link was reported: %s", stderr)
	}
}

func TestIgnoresLinksInCodeFences(t *testing.T) {
	files := validSiteFiles()
	files["docs/index.md"] = "# Home\n\n```markdown\n[Not a link](missing.md)\n```\n\n[Glossary](glossary.md)\n"
	root := writeFixture(t, files)
	stdout, stderr, code := runFixture(t, root)
	if code != 0 {
		t.Fatalf("exit = %d, stdout = %s, stderr = %s", code, stdout, stderr)
	}
}

func fullFinalSiteFiles() map[string]string {
	files := make(map[string]string, len(requiredExactPages)+1)
	var pinned []string
	for _, page := range requiredExactPages {
		content := "# Page\n"
		if page == "docs/glossary.md" {
			content = testDocsGlossary
		}
		if page == "docs/index.md" {
			content = "# Home\n\n[Glossary](glossary.md)\n"
		}
		files[page] = content
		pinned = append(pinned, strings.TrimPrefix(page, "docs/"))
	}
	extra := "docs/adr/0001-foundations.md"
	files[extra] = "# Page\n"
	pinned = append(pinned, strings.TrimPrefix(extra, "docs/"))
	files["zensical.toml"] = navConfig(pinned...)
	return files
}

func TestFinalModeRequiresEveryPageInMap(t *testing.T) {
	files := fullFinalSiteFiles()
	root := writeFixture(t, files)
	stdout, stderr, code := runFixture(t, root, "-final")
	if code != 0 {
		t.Fatalf("full fixture exit = %d, stdout = %s, stderr = %s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "documentation checks passed") {
		t.Fatalf("stdout = %s", stdout)
	}
}

func TestFinalModeCatchesMissingMapPage(t *testing.T) {
	files := fullFinalSiteFiles()
	deleted := "docs/guides/features/editing.md"
	delete(files, deleted)
	files["zensical.toml"] = rewriteNavWithout(t, files["zensical.toml"], "guides/features/editing.md")
	root := writeFixture(t, files)

	stdout, stderr, code := runFixture(t, root)
	if code != 0 {
		t.Fatalf("non-final exit = %d, stdout = %s, stderr = %s", code, stdout, stderr)
	}
	stdout, stderr, code = runFixture(t, root, "-final")
	if code != 1 {
		t.Fatalf("final exit = %d, stdout = %s, stderr = %s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "required page "+deleted+" does not exist") {
		t.Fatalf("stderr = %s", stderr)
	}
	_ = stdout
}

func TestFinalModeCatchesMissingPagePattern(t *testing.T) {
	files := fullFinalSiteFiles()
	delete(files, "docs/adr/0001-foundations.md")
	files["zensical.toml"] = rewriteNavWithout(t, files["zensical.toml"], "adr/0001-foundations.md")
	root := writeFixture(t, files)
	stdout, stderr, code := runFixture(t, root, "-final")
	if code != 1 {
		t.Fatalf("exit = %d, stdout = %s, stderr = %s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "docs/adr/0001-...") {
		t.Fatalf("stderr = %s", stderr)
	}
}

func rewriteNavWithout(t *testing.T, config, page string) string {
	t.Helper()
	var b strings.Builder
	for line := range strings.SplitSeq(config, "\n") {
		if strings.Contains(line, fmt.Sprintf("%q", page)) {
			continue
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String()
}

func runFixture(t *testing.T, root string, extraArgs ...string) (string, string, int) {
	t.Helper()
	args := append([]string{"-root", root}, extraArgs...)
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return stdout.String(), stderr.String(), code
}
