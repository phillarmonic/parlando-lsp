package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	navAssignmentRE = regexp.MustCompile(`(?m)^\s*nav\s*=\s*\[`)
	inlineLinkRE    = regexp.MustCompile(`!?\[[^\]]*\]\(([^)\s]+)(?:\s+["'][^"']*["'])?\)`)
	schemeRE        = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
)

var requiredExactPages = []string{
	"docs/index.md",
	"docs/getting-started.md",
	"docs/architecture.md",
	"docs/guides/building-a-server.md",
	"docs/guides/positions-and-edits.md",
	"docs/guides/features/diagnostics.md",
	"docs/guides/features/completion-hover.md",
	"docs/guides/features/navigation-symbols.md",
	"docs/guides/features/editing.md",
	"docs/reference/api.md",
	"docs/reference/protocol-versions.md",
	"docs/reference/errors.md",
	"docs/reference/example-server.md",
	"docs/glossary.md",
	"docs/changelog.md",
}

type requiredPattern struct {
	match func(string) bool
	label string
	glob  string
}

var requiredPagePatterns = []requiredPattern{
	{
		label: "docs/adr/0001-...",
		glob:  "docs/adr/0001-*.md",
		match: func(name string) bool {
			return strings.HasPrefix(name, "0001-") && strings.HasSuffix(name, ".md")
		},
	},
}

func checkDocs(root string, final bool) ([]string, error) {
	var findings []string
	add := func(format string, args ...any) {
		findings = append(findings, fmt.Sprintf(format, args...))
	}

	docsDir := filepath.Join(root, "docs")
	info, err := os.Stat(docsDir)
	if err != nil {
		return nil, fmt.Errorf("docs directory: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", docsDir)
	}

	pages, err := listMarkdownPages(docsDir)
	if err != nil {
		return nil, err
	}
	pinned, err := readPinnedPages(filepath.Join(root, "zensical.toml"))
	if err != nil {
		return nil, err
	}

	pageSet := make(map[string]struct{}, len(pages))
	for _, page := range pages {
		pageSet[page] = struct{}{}
	}
	pinnedSet := make(map[string]struct{}, len(pinned))
	for _, page := range pinned {
		pinnedSet[page] = struct{}{}
	}

	for _, page := range pinned {
		if _, ok := pageSet[page]; !ok {
			add("pinned page docs/%s does not exist", page)
		}
	}
	for _, page := range pages {
		if _, ok := pinnedSet[page]; !ok {
			add("page docs/%s is not pinned in zensical.toml nav", page)
		}
	}

	for _, page := range pages {
		content, err := readRepositoryFile(filepath.Join(docsDir, filepath.FromSlash(page)))
		if err != nil {
			return nil, fmt.Errorf("read docs/%s: %w", page, err)
		}
		for _, target := range markdownLinks(string(content)) {
			if linkIsExternal(target) {
				continue
			}
			if !linkExists(docsDir, page, target) {
				add("broken internal link in docs/%s: %s", page, target)
			}
		}
	}

	if final {
		findings = append(findings, checkFinalPages(root)...)
	}
	return findings, nil
}

func listMarkdownPages(docsDir string) ([]string, error) {
	var pages []string
	err := filepath.WalkDir(docsDir, func(filePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if filePath != docsDir && strings.HasPrefix(entry.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(entry.Name(), ".md") {
			return nil
		}
		rel, err := filepath.Rel(docsDir, filePath)
		if err != nil {
			return err
		}
		pages = append(pages, path.Clean(filepath.ToSlash(rel)))
		return nil
	})
	slices.Sort(pages)
	return pages, err
}

func readPinnedPages(zensicalPath string) ([]string, error) {
	content, err := readRepositoryFile(zensicalPath)
	if err != nil {
		return nil, fmt.Errorf("read zensical.toml: %w", err)
	}
	return parseNavPages(string(content))
}

func parseNavPages(content string) ([]string, error) {
	loc := navAssignmentRE.FindStringIndex(content)
	if loc == nil {
		return nil, errors.New("zensical.toml: nav array not found")
	}
	start := loc[1] - 1

	depth := 0
	inString := false
	escaped := false
	inComment := false
	var current strings.Builder
	var pages []string

	for i := start; i < len(content); i++ {
		c := content[i]
		if inComment {
			if c == '\n' {
				inComment = false
			}
			continue
		}
		if inString {
			if escaped {
				current.WriteByte(c)
				escaped = false
				continue
			}
			if c == '\\' {
				current.WriteByte(c)
				escaped = true
				continue
			}
			if c == '"' {
				inString = false
				raw := current.String()
				current.Reset()
				value, err := strconv.Unquote(`"` + raw + `"`)
				if err != nil {
					value = raw
				}
				if strings.HasSuffix(value, ".md") {
					pages = append(pages, path.Clean(value))
				}
				continue
			}
			current.WriteByte(c)
			continue
		}
		switch c {
		case '"':
			inString = true
			current.Reset()
		case '#':
			inComment = true
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return dedupe(pages), nil
			}
		}
	}
	return nil, errors.New("zensical.toml: unterminated nav array")
}

func dedupe(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	result := make([]string, 0, len(items))
	for _, item := range items {
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		result = append(result, item)
	}
	return result
}

func markdownLinks(content string) []string {
	var links []string
	fenceChar := byte(0)
	fenceLen := 0
	for line := range strings.SplitSeq(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if fenceChar != 0 {
			if countLeading(trimmed, fenceChar) >= fenceLen && strings.Trim(trimmed, string(fenceChar)+" \t") == "" {
				fenceChar = 0
				fenceLen = 0
			}
			continue
		}
		if c, n := openingFence(trimmed); c != 0 {
			fenceChar, fenceLen = c, n
			continue
		}
		line = stripInlineCode(line)
		for _, match := range inlineLinkRE.FindAllStringSubmatch(line, -1) {
			if len(match) < 2 {
				continue
			}
			target := strings.TrimSpace(match[1])
			if strings.HasPrefix(target, "<") && strings.HasSuffix(target, ">") {
				target = strings.TrimSpace(target[1 : len(target)-1])
			}
			links = append(links, target)
		}
	}
	return links
}

func openingFence(trimmed string) (byte, int) {
	if len(trimmed) < 3 || (trimmed[0] != '`' && trimmed[0] != '~') {
		return 0, 0
	}
	count := countLeading(trimmed, trimmed[0])
	if count < 3 {
		return 0, 0
	}
	return trimmed[0], count
}

func countLeading(value string, target byte) int {
	count := 0
	for i := 0; i < len(value); i++ {
		if value[i] != target {
			break
		}
		count++
	}
	return count
}

func stripInlineCode(line string) string {
	var b strings.Builder
	inCode := false
	for i := 0; i < len(line); i++ {
		if line[i] == '`' {
			inCode = !inCode
			b.WriteByte(' ')
			continue
		}
		if inCode {
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(line[i])
	}
	return b.String()
}

func linkIsExternal(target string) bool {
	if target == "" || strings.HasPrefix(target, "#") {
		return true
	}
	if strings.HasPrefix(target, "//") {
		return true
	}
	return schemeRE.MatchString(target)
}

func linkExists(docsDir, page, target string) bool {
	link := target
	if before, _, ok := strings.Cut(link, "#"); ok {
		link = before
	}
	if before, _, ok := strings.Cut(link, "?"); ok {
		link = before
	}
	if link == "" {
		return true
	}
	if unescaped, err := url.PathUnescape(link); err == nil {
		link = unescaped
	}

	var candidate string
	if after, ok := strings.CutPrefix(link, "/"); ok {
		candidate = filepath.Join(docsDir, filepath.FromSlash(after))
	} else {
		pageDir := path.Dir(page)
		if pageDir == "." {
			pageDir = ""
		}
		rel := path.Clean(path.Join(pageDir, link))
		candidate = filepath.Join(docsDir, filepath.FromSlash(rel))
	}

	info, err := os.Stat(candidate)
	if err != nil {
		return false
	}
	if !info.IsDir() {
		return true
	}
	for _, index := range []string{"index.md", "README.md"} {
		indexInfo, err := os.Stat(filepath.Join(candidate, index))
		if err == nil && !indexInfo.IsDir() {
			return true
		}
	}
	return false
}

func readRepositoryFile(filePath string) ([]byte, error) {
	//nolint:gosec // docscheck reads files beneath the repository root it is given.
	return os.ReadFile(filePath)
}

func checkFinalPages(root string) []string {
	var findings []string
	for _, page := range requiredExactPages {
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(page)))
		if err != nil || info.IsDir() {
			findings = append(findings, fmt.Sprintf("final: required page %s does not exist", page))
		}
	}
	for _, requirement := range requiredPagePatterns {
		matches, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(requirement.glob)))
		if err != nil {
			findings = append(findings, fmt.Sprintf("final: invalid page pattern %s: %v", requirement.label, err))
			continue
		}
		found := false
		for _, match := range matches {
			info, err := os.Stat(match)
			if err != nil || info.IsDir() {
				continue
			}
			if requirement.match(filepath.Base(match)) {
				found = true
				break
			}
		}
		if !found {
			findings = append(findings, fmt.Sprintf("final: required page matching %s does not exist", requirement.label))
		}
	}
	return findings
}

func printTo(w io.Writer, format string, args ...any) {
	if _, err := fmt.Fprintf(w, format, args...); err != nil {
		return
	}
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("docscheck", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "repository root")
	final := flags.Bool("final", false, "require every page in the required documentation page map")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	findings, err := checkDocs(*root, *final)
	if err != nil {
		printTo(stderr, "docscheck: %v\n", err)
		return 2
	}
	if len(findings) == 0 {
		printTo(stdout, "docscheck: documentation checks passed\n")
		return 0
	}
	for _, finding := range findings {
		printTo(stderr, "docscheck: %s\n", finding)
	}
	printTo(stderr, "docscheck: %d finding(s)\n", len(findings))
	return 1
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
