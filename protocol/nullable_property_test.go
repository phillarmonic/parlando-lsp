package protocol_test

import (
	"bytes"
	"encoding/json/v2"
	"math/rand/v2"
	"testing"

	"github.com/phillarmonic/parlando-lsp/protocol"
)

func propertyStrings() []string {
	return []string{
		"",
		"a",
		"plain text",
		"héllo",
		"😀",
		"e\u0301",
		"👩\u200d💻",
		"line\nbreak\r\n",
		"quote\"backslash\\slash",
		"tab\tand\x00control",
		"日本語",
		"\u2028\u2029",
	}
}

type stringHolder struct {
	Value protocol.Nullable[string] `json:"value,omitzero"`
}

type requiredStringHolder struct {
	Value protocol.Nullable[string] `json:"value"`
}

type requiredInt32Holder struct {
	Value protocol.Nullable[int32] `json:"value"`
}

type listHolder struct {
	Value protocol.Nullable[[]string] `json:"value,omitzero"`
}

func TestNullablePropertyRoundTripsSeededStates(t *testing.T) {
	corpus := propertyStrings()
	rng := rand.New(rand.NewPCG(20261215, 0x0a11))

	// Optional omitzero fields: absent is omitted and round-trips as absent;
	// null and value stay distinct.
	for _, s := range corpus {
		states := []protocol.Nullable[string]{
			{},
			protocol.NullOf[string](),
			protocol.Some(s),
		}
		for _, state := range states {
			holder := stringHolder{Value: state}
			encoded, err := json.Marshal(holder)
			if err != nil {
				t.Fatalf("Marshal(%q state %v): %v", s, state.State(), err)
			}
			var decoded stringHolder
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatalf("Unmarshal(%s): %v", encoded, err)
			}
			if decoded.Value.State() != state.State() {
				t.Fatalf("state after round trip = %v, want %v (JSON %s)", decoded.Value.State(), state.State(), encoded)
			}
			if state.State() != protocol.NullableValue {
				if _, present := decoded.Value.Get(); present {
					t.Fatalf("state %v unexpectedly carries a value", state.State())
				}
				if state.IsAbsent() && bytes.Contains(encoded, []byte(`"value"`)) {
					t.Fatalf("absent omitzero field was encoded: %s", encoded)
				}
				if state.IsNull() && !bytes.Contains(encoded, []byte(`"value":null`)) {
					t.Fatalf("explicit null was not encoded: %s", encoded)
				}
				continue
			}
			got, ok := decoded.Value.Get()
			if !ok || got != s {
				t.Fatalf("value after round trip = %q, ok=%v, want %q", got, ok, s)
			}
			if !bytes.Contains(encoded, []byte(`"value":`)) || bytes.Contains(encoded, []byte(`"value":null`)) {
				t.Fatalf("value state encoded ambiguously: %s", encoded)
			}
		}
	}

	// Required nullable fields: absent encodes as JSON null (the wire has no
	// separate absent state), while null and value remain distinguishable.
	for _, s := range corpus {
		for _, state := range []protocol.Nullable[string]{{}, protocol.NullOf[string](), protocol.Some(s)} {
			holder := requiredStringHolder{Value: state}
			encoded, err := json.Marshal(holder)
			if err != nil {
				t.Fatalf("Marshal required(%q state %v): %v", s, state.State(), err)
			}
			var decoded requiredStringHolder
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatalf("Unmarshal required(%s): %v", encoded, err)
			}
			wantState := state.State()
			if wantState == protocol.NullableAbsent {
				wantState = protocol.NullableNull
			}
			if decoded.Value.State() != wantState {
				t.Fatalf("required state after round trip = %v, want %v (JSON %s)", decoded.Value.State(), wantState, encoded)
			}
			if wantState == protocol.NullableValue {
				got, ok := decoded.Value.Get()
				if !ok || got != s {
					t.Fatalf("required value after round trip = %q, ok=%v, want %q", got, ok, s)
				}
			}
		}
	}

	// Required int32 nullable with seeded numeric values including zero.
	numbers := []int32{0, 1, -1, 2147483647, -2147483648}
	for range 32 {
		numbers = append(numbers, int32(rng.Uint64()))
	}
	for _, n := range numbers {
		for _, state := range []protocol.Nullable[int32]{{}, protocol.NullOf[int32](), protocol.Some(n)} {
			holder := requiredInt32Holder{Value: state}
			encoded, err := json.Marshal(holder)
			if err != nil {
				t.Fatalf("Marshal int32(%d state %v): %v", n, state.State(), err)
			}
			var decoded requiredInt32Holder
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatalf("Unmarshal int32(%s): %v", encoded, err)
			}
			wantState := state.State()
			if wantState == protocol.NullableAbsent {
				wantState = protocol.NullableNull
			}
			if decoded.Value.State() != wantState {
				t.Fatalf("int32 state after round trip = %v, want %v (JSON %s)", decoded.Value.State(), wantState, encoded)
			}
			if wantState == protocol.NullableValue {
				got, ok := decoded.Value.Get()
				if !ok || got != n {
					t.Fatalf("int32 value after round trip = %d, ok=%v, want %d", got, ok, n)
				}
			}
		}
	}

	// Composite nullable values preserve element contents.
	lists := [][]string{nil, {}, {"a", "é", "😀"}, append([]string(nil), corpus...)}
	for _, list := range lists {
		for _, state := range []protocol.Nullable[[]string]{{}, protocol.NullOf[[]string](), protocol.Some(list)} {
			holder := listHolder{Value: state}
			encoded, err := json.Marshal(holder)
			if err != nil {
				t.Fatalf("Marshal list state %v: %v", state.State(), err)
			}
			var decoded listHolder
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatalf("Unmarshal list %s: %v", encoded, err)
			}
			if decoded.Value.State() != state.State() {
				t.Fatalf("list state after round trip = %v, want %v", decoded.Value.State(), state.State())
			}
			if state.State() == protocol.NullableValue {
				got, _ := decoded.Value.Get()
				if len(got) != len(list) {
					t.Fatalf("list length after round trip = %d, want %d", len(got), len(list))
				}
				for i := range list {
					if got[i] != list[i] {
						t.Fatalf("list[%d] after round trip = %q, want %q", i, got[i], list[i])
					}
				}
			}
		}
	}
}
