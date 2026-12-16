package protocol_test

import (
	"reflect"
	"testing"

	"github.com/phillarmonic/parlando-lsp/protocol"
)

type sampleParams struct {
	URI string `json:"uri"`
}

type sampleResult struct {
	Count int `json:"count"`
}

func TestRequestDescriptorExposesMetadataAsImmutableValue(t *testing.T) {
	meta := protocol.MethodMeta{
		Method:                  "textDocument/hover",
		Direction:               protocol.ClientToServer,
		ServerCapability:        "hoverProvider",
		ClientCapability:        "textDocument.hover",
		RegistrationMethod:      "textDocument/registerCapability",
		RegistrationOptions:     reflect.TypeFor[sampleResult](),
		PartialResult:           reflect.TypeFor[[]sampleResult](),
		ErrorData:               reflect.TypeFor[sampleParams](),
		RuntimeOwned:            true,
		DynamicRegistrationOnly: true,
	}
	descriptor := protocol.NewRequest[sampleParams, protocol.Nullable[sampleResult]](meta)

	if descriptor.Method() != meta.Method {
		t.Errorf("Method = %q", descriptor.Method())
	}
	if descriptor.Direction() != protocol.ClientToServer || descriptor.Direction().String() != "clientToServer" || !descriptor.Direction().Valid() {
		t.Errorf("Direction = %q", descriptor.Direction())
	}
	if descriptor.ServerCapability() != "hoverProvider" || descriptor.ClientCapability() != "textDocument.hover" {
		t.Errorf("capabilities = %q / %q", descriptor.ServerCapability(), descriptor.ClientCapability())
	}
	if descriptor.RegistrationMethod() != meta.RegistrationMethod {
		t.Errorf("RegistrationMethod = %q", descriptor.RegistrationMethod())
	}
	if !descriptor.RuntimeOwned() || !descriptor.DynamicRegistrationOnly() {
		t.Error("descriptor classification flags did not round-trip")
	}
	if descriptor.RegistrationOptionsType() != reflect.TypeFor[sampleResult]() ||
		descriptor.PartialResultType() != reflect.TypeFor[[]sampleResult]() ||
		descriptor.ErrorDataType() != reflect.TypeFor[sampleParams]() {
		t.Error("registration or auxiliary types did not round-trip")
	}
	if descriptor.ParamsType() != reflect.TypeFor[sampleParams]() {
		t.Errorf("ParamsType = %v", descriptor.ParamsType())
	}
	wantResult := reflect.TypeFor[protocol.Nullable[sampleResult]]()
	if descriptor.ResultType() != wantResult {
		t.Errorf("ResultType = %v, want %v", descriptor.ResultType(), wantResult)
	}

	// Descriptors are comparable values, not pointers, so they work as map keys
	// and copies cannot alias mutable state.
	copyOfDescriptor := descriptor
	if copyOfDescriptor != descriptor {
		t.Error("copied descriptor is not equal")
	}
	keys := map[protocol.Request[sampleParams, protocol.Nullable[sampleResult]]]string{
		descriptor: "hover",
	}
	if keys[copyOfDescriptor] != "hover" {
		t.Error("descriptor map lookup failed")
	}

	zero := protocol.Request[sampleParams, sampleResult]{}
	if zero.Method() != "" || zero.Direction() != "" || zero.ServerCapability() != "" || zero.ClientCapability() != "" || zero.RuntimeOwned() || zero.DynamicRegistrationOnly() {
		t.Error("zero request descriptor has unexpected metadata")
	}
}

func TestNotificationDescriptorExposesMetadata(t *testing.T) {
	meta := protocol.MethodMeta{
		Method:                  "textDocument/didOpen",
		Direction:               protocol.ClientToServer,
		ClientCapability:        "textDocument.synchronization",
		RegistrationMethod:      "textDocument/registerCapability",
		RegistrationOptions:     reflect.TypeFor[sampleParams](),
		RuntimeOwned:            true,
		DynamicRegistrationOnly: true,
	}
	descriptor := protocol.NewNotification[sampleParams](meta)

	if descriptor.Method() != meta.Method {
		t.Errorf("Method = %q", descriptor.Method())
	}
	if descriptor.Direction() != protocol.ClientToServer || descriptor.Direction() != "clientToServer" {
		t.Errorf("Direction = %q", descriptor.Direction())
	}
	if descriptor.ServerCapability() != "" || descriptor.ClientCapability() != "textDocument.synchronization" {
		t.Errorf("capabilities = %q / %q", descriptor.ServerCapability(), descriptor.ClientCapability())
	}
	if descriptor.RegistrationMethod() != meta.RegistrationMethod {
		t.Errorf("RegistrationMethod = %q", descriptor.RegistrationMethod())
	}
	if !descriptor.RuntimeOwned() || !descriptor.DynamicRegistrationOnly() {
		t.Error("notification classification flags did not round-trip")
	}
	if descriptor.RegistrationOptionsType() != reflect.TypeFor[sampleParams]() {
		t.Error("registration options type did not round-trip")
	}
	if descriptor.ParamsType() != reflect.TypeFor[sampleParams]() {
		t.Errorf("ParamsType = %v", descriptor.ParamsType())
	}
	copyOfDescriptor := descriptor
	if copyOfDescriptor != descriptor {
		t.Error("copied notification descriptor is not equal")
	}
	if !protocol.Both.Valid() || !protocol.ServerToClient.Valid() || protocol.Direction("bad").Valid() {
		t.Error("Direction.Valid mismatch")
	}
}
