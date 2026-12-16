// Package protocol provides the version-neutral LSP runtime shared by the
// generated protocol packages: versions and profiles, nullable fields, raw JSON
// values, or-type matching helpers and typed method descriptors.
package protocol

import (
	"errors"
	"fmt"
)

// Version identifies an LSP specification revision vendored by Parlando.
type Version string

// Supported LSP revisions.
const (
	V317 Version = "3.17"
	V318 Version = "3.18"
)

// String returns the "<major>.<minor>" spelling of the revision.
func (v Version) String() string { return string(v) }

// Valid reports whether v is a supported revision.
func (v Version) Valid() bool { return v == V317 || v == V318 }

// ParseVersion parses a supported LSP revision. Both the short "3.17" spelling
// and the metaModel's "3.17.0" spelling are accepted.
func ParseVersion(text string) (Version, error) {
	switch text {
	case "3.17", "3.17.0":
		return V317, nil
	case "3.18", "3.18.0":
		return V318, nil
	default:
		return "", fmt.Errorf("protocol: unsupported LSP version %q", text)
	}
}

// ErrUnknownProfile reports an unrecognized protocol profile.
var ErrUnknownProfile = errors.New("protocol: unknown profile")

// Profile selects which revision's fields may be emitted on the wire.
type Profile string

// Supported protocol profiles.
const (
	// Profile317 emits only LSP 3.17 fields.
	Profile317 Profile = "3.17"
	// Profile318 emits LSP 3.18 fields.
	Profile318 Profile = "3.18"
	// ProfileCompatible emits 3.17 fields plus each 3.18 addition whose
	// governing client capability the client advertised.
	ProfileCompatible Profile = "compatible"
)

// String returns the profile's wire-neutral name.
func (p Profile) String() string { return string(p) }

// Valid reports whether p is a supported profile.
func (p Profile) Valid() bool {
	return p == Profile317 || p == Profile318 || p == ProfileCompatible
}

// ParseProfile parses a supported profile name.
func ParseProfile(text string) (Profile, error) {
	profile := Profile(text)
	if !profile.Valid() {
		return "", fmt.Errorf("%w: %q", ErrUnknownProfile, text)
	}
	return profile, nil
}
