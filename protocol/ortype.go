package protocol

import (
	"bytes"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
)

// Matcher scores how well a raw JSON value fits one member of an or-type. Zero
// means the member cannot match; a higher score is a closer fit. Generated
// or-types decode through ResolveVariant, which rejects ties between members
// instead of picking one arbitrarily.
type Matcher func(jsontext.Value) int

// Matcher scores.
const (
	NoMatch    = 0
	KindMatch  = 1
	ExactMatch = 2
)

// Best returns the index of the best-scoring matcher, or -1 when none matches.
// It picks the first listed matcher on a tie; generated or-types use
// ResolveVariant, which reports a tie as an ambiguous *VariantError.
func Best(value jsontext.Value, matchers ...Matcher) int {
	best, score := -1, NoMatch
	for i, matcher := range matchers {
		if candidate := matcher(value); candidate > score {
			best, score = i, candidate
		}
	}
	return best
}

// ResolveVariant returns the index of the unique best-scoring member of an
// or-type. typeName is the generated or-type name and members names each
// variant in the same order as matchers. When no member matches, or when two
// or more members tie for the best score, ResolveVariant returns a
// *VariantError naming the or-type and its members.
func ResolveVariant(value jsontext.Value, typeName string, members []string, matchers ...Matcher) (int, error) {
	best, index := NoMatch, -1
	var tied []int
	for i, matcher := range matchers {
		score := matcher(value)
		if score == NoMatch {
			continue
		}
		switch {
		case score > best:
			best, index = score, i
			tied = []int{i}
		case score == best:
			tied = append(tied, i)
		}
	}
	if index < 0 {
		names := slices.Clone(members)
		return -1, &VariantError{
			Type:    typeName,
			Member:  strings.Join(names, ", "),
			Members: names,
			Kind:    value.Kind(),
		}
	}
	if len(tied) > 1 {
		names := make([]string, 0, len(tied))
		for _, i := range tied {
			name := fmt.Sprintf("member %d", i)
			if i < len(members) && members[i] != "" {
				name = members[i]
			}
			names = append(names, name)
		}
		return -1, &VariantError{
			Type:      typeName,
			Member:    strings.Join(names, ", "),
			Members:   names,
			Kind:      value.Kind(),
			Ambiguous: true,
		}
	}
	return index, nil
}

// MatchAny accepts every JSON value.
func MatchAny(jsontext.Value) int { return KindMatch }

// MatchNull matches JSON null.
func MatchNull(value jsontext.Value) int { return kindScore(value, jsontext.KindNull) }

// MatchBool matches true and false.
func MatchBool(value jsontext.Value) int {
	if kind := value.Kind(); kind == jsontext.KindTrue || kind == jsontext.KindFalse {
		return KindMatch
	}
	return NoMatch
}

// MatchString matches any JSON string.
func MatchString(value jsontext.Value) int {
	return kindScore(value, jsontext.KindString)
}

// MatchDecimal matches any JSON number.
func MatchDecimal(value jsontext.Value) int {
	return kindScore(value, jsontext.KindNumber)
}

// MatchInteger matches an integer in the LSP integer range.
func MatchInteger(value jsontext.Value) int {
	number, ok := decodeNumber(value)
	if !ok || number != math.Trunc(number) || number < math.MinInt32 || number > math.MaxInt32 {
		return NoMatch
	}
	return KindMatch
}

// MatchUinteger matches an integer in the LSP uinteger range (0 to 2^31-1).
func MatchUinteger(value jsontext.Value) int {
	number, ok := decodeNumber(value)
	if !ok || number != math.Trunc(number) || number < 0 || number > math.MaxInt32 {
		return NoMatch
	}
	return KindMatch
}

// MatchStringLiteral matches exactly the string literal.
func MatchStringLiteral(value jsontext.Value, literal string) int {
	var decoded string
	if value.Kind() != jsontext.KindString || json.Unmarshal(value, &decoded) != nil || decoded != literal {
		return NoMatch
	}
	return ExactMatch
}

// MatchEnum matches an enumeration value. kind is the matcher for the
// enumeration's underlying type; known values score higher than custom ones.
func MatchEnum[T comparable](value jsontext.Value, kind Matcher, known []T) int {
	if kind(value) == NoMatch {
		return NoMatch
	}
	var decoded T
	if json.Unmarshal(value, &decoded) == nil && slices.Contains(known, decoded) {
		return ExactMatch
	}
	return KindMatch
}

const maxMatchScore = 1 << 20

// MatchArray matches an array whose every element matches elem. The score is
// the weakest element's; an empty array is a kind match.
func MatchArray(value jsontext.Value, elem Matcher) int {
	if value.Kind() != jsontext.KindBeginArray {
		return NoMatch
	}
	score := maxMatchScore
	empty := true
	err := each(value, jsontext.KindBeginArray, func(_ string, element jsontext.Value) bool {
		empty = false
		score = min(score, elem(element))
		return score != NoMatch
	})
	if err != nil {
		return NoMatch
	}
	if empty {
		return KindMatch
	}
	return score
}

// MatchTuple matches an array with exactly one element per matcher.
func MatchTuple(value jsontext.Value, items ...Matcher) int {
	if value.Kind() != jsontext.KindBeginArray {
		return NoMatch
	}
	score, index := maxMatchScore, 0
	err := each(value, jsontext.KindBeginArray, func(_ string, element jsontext.Value) bool {
		if index >= len(items) {
			score = NoMatch
			return false
		}
		score = min(score, items[index](element))
		index++
		return score != NoMatch
	})
	if err != nil || index != len(items) {
		return NoMatch
	}
	return score
}

// MatchMap matches an object whose every member value matches value.
func MatchMap(value jsontext.Value, member Matcher) int {
	if value.Kind() != jsontext.KindBeginObject {
		return NoMatch
	}
	score := maxMatchScore
	empty := true
	err := each(value, jsontext.KindBeginObject, func(_ string, element jsontext.Value) bool {
		empty = false
		score = min(score, member(element))
		return score != NoMatch
	})
	if err != nil {
		return NoMatch
	}
	if empty {
		return KindMatch
	}
	return score
}

// MatchOr matches the best of several matchers, nesting an or-type inside
// another.
func MatchOr(value jsontext.Value, matchers ...Matcher) int {
	score := NoMatch
	for _, matcher := range matchers {
		score = max(score, matcher(value))
	}
	return score
}

// Shape describes a structure's member layout, enough to distinguish
// structures in an or-type.
type Shape struct {
	// Literals maps members typed as string literals to that literal, such as
	// "kind": "create".
	Literals map[string]string
	Optional []string
	Required []string
}

const exactShapeStride = 256

// MatchObject matches an object that has every required member of shape and
// whose literal members hold their literals. An object with no unexpected
// members is an exact match. Exact matches score above ExactMatch by
// specificity: shapes requiring more members score higher, and shapes with
// fewer optional members break a remaining tie, so an or-type prefers a
// narrower member without making symmetric overlaps silently ambiguous.
func MatchObject(value jsontext.Value, shape *Shape) int {
	if shape == nil || value.Kind() != jsontext.KindBeginObject {
		return NoMatch
	}
	seen := 0
	exact, ok := true, true
	err := each(value, jsontext.KindBeginObject, func(name string, element jsontext.Value) bool {
		if literal, isLiteral := shape.Literals[name]; isLiteral && MatchStringLiteral(element, literal) == NoMatch {
			ok = false
			return false
		}
		switch {
		case slices.Contains(shape.Required, name):
			seen++
		case slices.Contains(shape.Optional, name):
		default:
			exact = false
		}
		return true
	})
	if err != nil || !ok || seen != len(shape.Required) {
		return NoMatch
	}
	if exact {
		optional := min(len(shape.Optional), exactShapeStride-1)
		return (ExactMatch+len(shape.Required))*exactShapeStride - optional
	}
	return KindMatch
}

// VariantError reports a value that fits no member of an or-type, an
// ambiguous value that fits several members, a member whose decode failed, or
// an or-type holding a Go value of a type it does not allow.
type VariantError struct {
	// Cause is the member decode error, when a matched member failed to decode.
	Cause error
	// Value is the disallowed Go value, when encoding.
	Value any
	// Type is the generated or-type's name.
	Type string
	// Member names the failing or ambiguous member, or every expected member
	// when no member matched.
	Member string
	// Members lists the ambiguous or expected member names in metaModel order.
	Members []string
	// Kind is the unmatched or ambiguous JSON kind, when decoding.
	Kind jsontext.Kind
	// Ambiguous is true when several members tied for the best match.
	Ambiguous bool
}

// Unwrap returns the member decode error, if any.
func (e *VariantError) Unwrap() error { return e.Cause }

func (e *VariantError) Error() string {
	switch {
	case e.Cause != nil:
		if e.Member != "" {
			return fmt.Sprintf("%s: member %s: %v", e.Type, e.Member, e.Cause)
		}
		return fmt.Sprintf("%s: %v", e.Type, e.Cause)
	case e.Ambiguous:
		return fmt.Sprintf("%s: JSON %s ambiguously matches members %s", e.Type, e.Kind, strings.Join(e.Members, ", "))
	case e.Kind != jsontext.KindInvalid:
		if e.Member != "" {
			return fmt.Sprintf("%s: JSON %s matches no member (expected one of: %s)", e.Type, e.Kind, e.Member)
		}
		return fmt.Sprintf("%s: JSON %s matches no member", e.Type, e.Kind)
	case e.Value == nil:
		return e.Type + ": no member set"
	default:
		return fmt.Sprintf("%s: %T is not a member", e.Type, e.Value)
	}
}

func kindScore(value jsontext.Value, kind jsontext.Kind) int {
	if value.Kind() == kind {
		return KindMatch
	}
	return NoMatch
}

func decodeNumber(value jsontext.Value) (float64, bool) {
	if value.Kind() != jsontext.KindNumber {
		return 0, false
	}
	var number float64
	return number, json.Unmarshal(value, &number) == nil
}

// each calls visit for every element of an array or member of an object until
// visit returns false.
func each(value jsontext.Value, open jsontext.Kind, visit func(name string, element jsontext.Value) bool) error {
	dec := jsontext.NewDecoder(bytes.NewReader(value), jsontext.AllowDuplicateNames(true))
	opening, err := dec.ReadToken()
	if err != nil {
		return err
	}
	if opening.Kind() != open {
		return errors.New("protocol: unexpected JSON container kind")
	}
	for dec.PeekKind() != jsontext.KindEndArray && dec.PeekKind() != jsontext.KindEndObject {
		var name string
		if open == jsontext.KindBeginObject {
			token, err := dec.ReadToken()
			if err != nil {
				return err
			}
			name = token.String()
		}
		element, err := dec.ReadValue()
		if err != nil {
			return err
		}
		if !visit(name, element) {
			return nil
		}
	}
	return nil
}
