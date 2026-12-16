package version

import "testing"

func TestVersionIsNonEmpty(t *testing.T) {
	t.Parallel()
	if Version == "" {
		t.Fatal("Version must not be empty")
	}
}
