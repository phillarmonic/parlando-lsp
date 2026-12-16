package protocol_test

import (
	"errors"
	"testing"

	"github.com/phillarmonic/parlando-lsp/protocol"
)

func TestVersionAndProfileParsing(t *testing.T) {
	versions := []struct {
		text string
		want protocol.Version
	}{
		{"3.17", protocol.V317},
		{"3.17.0", protocol.V317},
		{"3.18", protocol.V318},
		{"3.18.0", protocol.V318},
	}
	for _, tt := range versions {
		got, err := protocol.ParseVersion(tt.text)
		if err != nil {
			t.Errorf("ParseVersion(%q): %v", tt.text, err)
			continue
		}
		if got != tt.want || got.String() != string(tt.want) || !got.Valid() {
			t.Errorf("ParseVersion(%q) = %q, want %q", tt.text, got, tt.want)
		}
	}
	for _, text := range []string{"", "3.16", "3.19", " 3.17", "v3.17"} {
		if _, err := protocol.ParseVersion(text); err == nil {
			t.Errorf("ParseVersion(%q) succeeded, want error", text)
		}
	}
	if protocol.Version("3.19").Valid() {
		t.Error("Version(3.19).Valid() = true, want false")
	}

	profiles := []protocol.Profile{
		protocol.Profile317,
		protocol.Profile318,
		protocol.ProfileCompatible,
	}
	for _, profile := range profiles {
		got, err := protocol.ParseProfile(profile.String())
		if err != nil || got != profile || !got.Valid() {
			t.Errorf("ParseProfile(%q) = %q, %v; want %q", profile, got, err, profile)
		}
	}
	_, err := protocol.ParseProfile("3.16")
	if !errors.Is(err, protocol.ErrUnknownProfile) {
		t.Errorf("ParseProfile(3.16) error = %v, want ErrUnknownProfile", err)
	}
	if protocol.Profile("").Valid() {
		t.Error("zero Profile should not be valid")
	}
}
