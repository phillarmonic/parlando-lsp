package protocol_test

import (
	"testing"

	json "encoding/json/v2"

	"github.com/phillarmonic/parlando-lsp/protocol"
)

type nullableHolder struct {
	Value protocol.Nullable[string] `json:"value,omitzero"`
}

func TestNullableStatesRoundTrip(t *testing.T) {
	tests := []struct {
		name      string
		wantJSON  string
		wantValue string
		input     nullableHolder
		wantState protocol.NullableState
	}{
		{
			name:      "absent omitted by omitzero",
			input:     nullableHolder{},
			wantJSON:  `{}`,
			wantState: protocol.NullableAbsent,
		},
		{
			name:      "explicit null is emitted",
			input:     nullableHolder{Value: protocol.NullOf[string]()},
			wantJSON:  `{"value":null}`,
			wantState: protocol.NullableNull,
		},
		{
			name:      "empty value stays distinct from absent",
			input:     nullableHolder{Value: protocol.Some("")},
			wantJSON:  `{"value":""}`,
			wantState: protocol.NullableValue,
			wantValue: "",
		},
		{
			name:      "non-empty value",
			input:     nullableHolder{Value: protocol.Some("hover")},
			wantJSON:  `{"value":"hover"}`,
			wantState: protocol.NullableValue,
			wantValue: "hover",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.input.Value.IsZero() != (tt.wantState == protocol.NullableAbsent) {
				t.Errorf("IsZero = %v for state %v", tt.input.Value.IsZero(), tt.wantState)
			}
			encoded, err := json.Marshal(tt.input)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			if string(encoded) != tt.wantJSON {
				t.Errorf("Marshal = %s, want %s", encoded, tt.wantJSON)
			}

			var decoded nullableHolder
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			if got := decoded.Value.State(); got != tt.wantState {
				t.Errorf("decoded state = %v, want %v", got, tt.wantState)
			}
			if decoded.Value.IsAbsent() != (tt.wantState == protocol.NullableAbsent) {
				t.Errorf("IsAbsent = %v", decoded.Value.IsAbsent())
			}
			if decoded.Value.IsNull() != (tt.wantState == protocol.NullableNull) {
				t.Errorf("IsNull = %v", decoded.Value.IsNull())
			}
			value, ok := decoded.Value.Get()
			if ok != (tt.wantState == protocol.NullableValue) {
				t.Errorf("Get ok = %v, want %v", ok, tt.wantState == protocol.NullableValue)
			}
			if ok && value != tt.wantValue {
				t.Errorf("Get value = %q, want %q", value, tt.wantValue)
			}
		})
	}
}

func TestNullableMissingAndDirectEncoding(t *testing.T) {
	var holder nullableHolder
	if err := json.Unmarshal([]byte("{}"), &holder); err != nil {
		t.Fatal(err)
	}
	if !holder.Value.IsAbsent() || !holder.Value.IsZero() {
		t.Errorf("missing member decoded as state %v", holder.Value.State())
	}

	encoded, err := json.Marshal(protocol.Nullable[int]{})
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != "null" {
		t.Errorf("absent direct encoding = %s, want null", encoded)
	}

	var decoded protocol.Nullable[int]
	if err := json.Unmarshal([]byte("null"), &decoded); err != nil {
		t.Fatal(err)
	}
	if !decoded.IsNull() || decoded.IsAbsent() || decoded.IsZero() {
		t.Errorf("null decoded as state %v (zero=%v)", decoded.State(), decoded.IsZero())
	}

	if err := json.Unmarshal([]byte(`"wrong"`), &decoded); err == nil {
		t.Error("decoding a string into Nullable[int] succeeded")
	}
}
