package gen

import (
	"errors"
	"fmt"
	"go/token"
	"strings"
	"unicode"
)

// acronymSuffixes maps the trailing word of a property name to its Go
// initialism spelling, so documentUri becomes DocumentURI.
var acronymSuffixes = []struct {
	from string
	to   string
}{
	{"Uri", "URI"},
	{"Id", "ID"},
	{"Url", "URL"},
}

// exported turns a metaModel identifier into an exported Go identifier. It
// preserves interior capitalization, so LSPAny stays LSPAny.
func exported(name string) string {
	if base, ok := strings.CutPrefix(name, "_"); ok {
		name = base
		suffix := "Base"
		baseName := exported(name)
		if baseName == "" {
			return suffix
		}
		return baseName + suffix
	}
	var b strings.Builder
	upper := true
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			upper = true
			continue
		}
		if upper {
			r = unicode.ToUpper(r)
			upper = false
		}
		b.WriteRune(r)
	}
	s := b.String()
	if s == "" {
		s = "X"
	}
	if first, _ := utf8FirstRune(s); unicode.IsDigit(first) {
		s = "N" + s
	}
	if token.Lookup(s).IsKeyword() {
		s += "Value"
	}
	return s
}

func utf8FirstRune(s string) (rune, int) {
	for _, r := range s {
		return r, len(string(r))
	}
	return 0, 0
}

// fieldName is the Go field name for a property.
func fieldName(prop string) string {
	s := exported(prop)
	for _, suffix := range acronymSuffixes {
		if base, ok := strings.CutSuffix(s, suffix.from); ok {
			return base + suffix.to
		}
	}
	return s
}

// methodIdent is the identifier stem for a method: textDocument/hover
// becomes TextDocumentHover and $/progress becomes Progress.
func methodIdent(method string) string {
	return exported(strings.TrimPrefix(method, "$/"))
}

// names hands out unique Go identifiers in one package.
type names map[string]bool

// reserve takes name and fails when it is already taken.
func (n names) reserve(name string) error {
	if name == "" {
		return errors.New("generated an empty identifier")
	}
	if n[name] {
		return fmt.Errorf("identifier %s is generated twice", name)
	}
	n[name] = true
	return nil
}

// docLines renders documentation as Go comment lines with the given indent.
func docLines(b *strings.Builder, indent, doc, deprecated string, proposed bool) {
	doc = strings.TrimSpace(strings.ReplaceAll(doc, "\r", ""))
	hasDoc := false
	if doc != "" {
		hasDoc = true
		for line := range strings.SplitSeq(doc, "\n") {
			writeComment(b, indent, line)
		}
	}
	if proposed {
		if hasDoc {
			writeComment(b, indent, "")
		}
		writeComment(b, indent, "Proposed: this is not final in the specification.")
		hasDoc = true
	}
	if deprecated != "" {
		if hasDoc {
			writeComment(b, indent, "")
		}
		writeComment(b, indent, "Deprecated: "+strings.ReplaceAll(deprecated, "\n", " "))
	}
}

func writeComment(b *strings.Builder, indent, line string) {
	line = strings.TrimRightFunc(line, unicode.IsSpace)
	if line == "" {
		fmt.Fprintf(b, "%s//\n", indent)
		return
	}
	fmt.Fprintf(b, "%s// %s\n", indent, line)
}

// constructorSuffix derives a readable identifier suffix from a Go type
// expression so generated or-type constructors stay deterministic and unique.
func constructorSuffix(expr string) string {
	var b strings.Builder
	upper := true
	for _, r := range expr {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if upper {
				r = unicode.ToUpper(r)
				upper = false
			}
			b.WriteRune(r)
		case r == '[':
			if !strings.HasSuffix(b.String(), "Slice") {
				b.WriteString("Slice")
			}
			upper = true
		default:
			upper = true
		}
	}
	s := b.String()
	s = strings.TrimPrefix(s, "Protocol")
	if s == "" {
		s = "Variant"
	}
	if first, _ := utf8FirstRune(s); unicode.IsDigit(first) {
		s = "N" + s
	}
	return s
}
