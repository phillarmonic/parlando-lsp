package metamodel

import (
	"embed"
	"fmt"
	"slices"
)

// UpstreamRepository and UpstreamCommit identify the official repository
// snapshot from which the vendored metaModels were copied.
const (
	UpstreamRepository = "https://github.com/microsoft/language-server-protocol"
	UpstreamCommit     = "6714b477746a6d4b29fb5510152a3b82206a2e16"
)

// Supported LSP specification versions, oldest first.
const (
	V317 = "3.17"
	V318 = "3.18"
)

//go:embed data/3.17/metaModel.json data/3.18/metaModel.json
var metaModels embed.FS

var versions = []string{V317, V318}

// Versions returns the supported LSP specification versions, oldest first.
func Versions() []string { return slices.Clone(versions) }

// Bytes returns the vendored metaModel.json bytes for version.
func Bytes(version string) ([]byte, error) {
	file, ok := modelFile(version)
	if !ok {
		return nil, unsupportedVersionError(version)
	}
	data, err := metaModels.ReadFile(file)
	if err != nil {
		return nil, &Error{File: file, Field: "$", Err: err}
	}
	return data, nil
}

func modelFile(version string) (string, bool) {
	switch version {
	case V317:
		return "data/3.17/metaModel.json", true
	case V318:
		return "data/3.18/metaModel.json", true
	default:
		return "", false
	}
}

func unsupportedVersionError(version string) *Error {
	return &Error{
		File:  version + "/metaModel.json",
		Field: "/metaData/version",
		Err:   fmt.Errorf("unsupported LSP version %q (supported: %v)", version, versions),
	}
}
