package protocol

import "fmt"

// ProfileError reports a value that has no representation in the active
// protocol profile, such as a SnippetTextEdit encoded under Profile317. Type
// names the Go type being encoded, Field names the JSON member, ValueType names
// the offending Go value type when it differs from Type, and Profile names the
// active profile.
type ProfileError struct {
	Profile   Profile
	Type      string
	Field     string
	ValueType string
	Reason    string
}

// Error returns a message naming the type, field and profile.
func (e *ProfileError) Error() string {
	target := e.Type
	if e.Field != "" {
		if target != "" {
			target += "." + e.Field
		} else {
			target = e.Field
		}
	}
	if target == "" {
		target = "value"
	}
	profile := e.Profile.String()
	if profile == "" {
		profile = "unknown"
	}
	if e.Reason != "" {
		return fmt.Sprintf("protocol: profile %s cannot encode %s: %s", profile, target, e.Reason)
	}
	return fmt.Sprintf("protocol: profile %s cannot encode %s", profile, target)
}
