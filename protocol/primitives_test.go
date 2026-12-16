package protocol_test

import (
	json "encoding/json/v2"
	"testing"

	"github.com/phillarmonic/parlando-lsp/protocol"
)

func TestNullOnlyEncodesAndAcceptsNull(t *testing.T) {
	encoded, err := json.Marshal(protocol.Null{})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if string(encoded) != "null" {
		t.Fatalf("Marshal(Null) = %s, want null", encoded)
	}
	var decoded protocol.Null
	if err := json.Unmarshal([]byte("null"), &decoded); err != nil {
		t.Fatalf("Unmarshal(null): %v", err)
	}
	for _, input := range []string{"{}", "0", "\"null\"", "false"} {
		if err := json.Unmarshal([]byte(input), &decoded); err == nil {
			t.Errorf("Unmarshal(%s) into Null succeeded, want error", input)
		}
	}
}

func TestNoParamsIsAnEmptyStruct(t *testing.T) {
	var zero protocol.NoParams
	if zero != (protocol.NoParams{}) {
		t.Fatal("NoParams zero value changed")
	}
}
