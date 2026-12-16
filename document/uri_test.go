package document

import (
	"errors"
	"testing"
)

func TestParseURINormalizesEquivalentFileURIs(t *testing.T) {
	plain, err := ParseURI("file:///a/b")
	if err != nil {
		t.Fatalf("ParseURI plain: %v", err)
	}
	encoded, err := ParseURI("file:///a/%62")
	if err != nil {
		t.Fatalf("ParseURI encoded: %v", err)
	}
	if plain.String() != "file:///a/b" {
		t.Fatalf("plain String = %q", plain.String())
	}
	if !plain.Equal(encoded) || encoded.String() != "file:///a/b" {
		t.Fatalf("encoded URI did not normalize: %q vs %q", plain.String(), encoded.String())
	}
	if got := encoded.Path(); got != "/a/b" {
		t.Fatalf("Path = %q, want /a/b", got)
	}
	if !plain.IsFile() || plain.Scheme() != "file" {
		t.Fatalf("scheme = %q, IsFile = %v", plain.Scheme(), plain.IsFile())
	}
}

func TestParseURIUnicodeRoundTrip(t *testing.T) {
	literal, err := ParseURI("file:///tmp/café/日本語.go")
	if err != nil {
		t.Fatalf("ParseURI literal: %v", err)
	}
	encoded, err := ParseURI("file:///tmp/caf%c3%a9/%e6%97%a5%e6%9c%ac%e8%aa%9e.go")
	if err != nil {
		t.Fatalf("ParseURI encoded: %v", err)
	}
	if !literal.Equal(encoded) {
		t.Fatalf("Unicode encodings differ:\n literal=%q\n encoded=%q", literal.String(), encoded.String())
	}
	want := "file:///tmp/caf%C3%A9/%E6%97%A5%E6%9C%AC%E8%AA%9E.go"
	if literal.String() != want {
		t.Fatalf("String = %q, want %q", literal.String(), want)
	}
	if literal.Path() != "/tmp/café/日本語.go" {
		t.Fatalf("Path = %q", literal.Path())
	}
	again, err := ParseURI(literal.String())
	if err != nil {
		t.Fatalf("reparse: %v", err)
	}
	if !again.Equal(literal) || again.Path() != literal.Path() {
		t.Fatalf("round-trip failed: %v vs %v", again, literal)
	}
}

func TestParseURIPreservesReservedBytes(t *testing.T) {
	slash, err := ParseURI("file:///a%2Fb")
	if err != nil {
		t.Fatalf("ParseURI: %v", err)
	}
	if slash.String() != "file:///a%2Fb" {
		t.Fatalf("encoded slash became %q", slash.String())
	}
	if slash.Path() != "/a/b" {
		t.Fatalf("Path = %q, want decoded /a/b", slash.Path())
	}
	space, err := ParseURI("file:///tmp/a b.go")
	if err != nil {
		t.Fatalf("ParseURI space: %v", err)
	}
	if space.String() != "file:///tmp/a%20b.go" {
		t.Fatalf("space URI = %q", space.String())
	}
	if space.Path() != "/tmp/a b.go" {
		t.Fatalf("space Path = %q", space.Path())
	}
}

func TestParseURIOtherSchemesAndCase(t *testing.T) {
	u, err := ParseURI("HTTPS://Example.COM/Path/%7euser?q=1#Frag%20ment")
	if err != nil {
		t.Fatalf("ParseURI: %v", err)
	}
	if u.Scheme() != "https" || u.IsFile() {
		t.Fatalf("scheme = %q, IsFile = %v", u.Scheme(), u.IsFile())
	}
	if u.Path() != "/Path/~user" {
		t.Fatalf("Path = %q", u.Path())
	}
	if u.Query() != "q=1" || u.Fragment() != "Frag ment" {
		t.Fatalf("Query = %q Fragment = %q", u.Query(), u.Fragment())
	}
	if u.String() != "https://example.com/Path/~user?q=1#Frag%20ment" {
		t.Fatalf("String = %q", u.String())
	}
	opaque, err := ParseURI("untitled:Untitled-1")
	if err != nil {
		t.Fatalf("ParseURI opaque: %v", err)
	}
	if opaque.Scheme() != "untitled" || opaque.String() != "untitled:Untitled-1" {
		t.Fatalf("opaque = %q scheme=%q", opaque.String(), opaque.Scheme())
	}
}

func TestParseURIRejectsInvalid(t *testing.T) {
	for _, text := range []string{"", "/no/scheme", "file:///bad%zz", "1bad://host/x", "file:///bad%2"} {
		_, err := ParseURI(text)
		if err == nil {
			t.Fatalf("ParseURI(%q) succeeded", text)
		}
		if !errors.Is(err, ErrInvalidURI) {
			t.Fatalf("ParseURI(%q) error = %v, want ErrInvalidURI", text, err)
		}
		uriErr, ok := errors.AsType[*URIError](err)
		if !ok || uriErr.Text != text || uriErr.Reason == "" {
			t.Fatalf("ParseURI(%q) error type = %#v", text, err)
		}
	}
	var zero URI
	if zero.Valid() {
		t.Fatal("zero URI reported valid")
	}
}
