package workspace

import (
	"bytes"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"slices"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

var (
	// ErrInvalidEdit reports a malformed workspace edit, operation or edit
	// element.
	ErrInvalidEdit = errors.New("workspace: invalid workspace edit")

	// ErrMissingAnnotation reports an annotationId that does not name a
	// changeAnnotations entry.
	ErrMissingAnnotation = errors.New("workspace: missing change annotation")

	// ErrInvalidAnnotation reports an empty change annotation identifier.
	ErrInvalidAnnotation = errors.New("workspace: invalid change annotation")
)

// Edit is an immutable value describing an LSP WorkspaceEdit plus optional
// 3.18 apply metadata. Build one with EditBuilder or EditFromWorkspaceEdit;
// accessors return copies so retained values cannot be mutated.
type Edit struct {
	changes                map[document.URI][]lsp318.TextEdit
	annotations            map[string]lsp318.ChangeAnnotation
	metadata               *lsp318.WorkspaceEditMetadata
	documentChanges        []lsp318.WorkspaceEditDocumentChanges
	documentChangesPresent bool
}

// EditBuilder accumulates a WorkspaceEdit. Add methods preserve insertion
// order; Build validates annotation references and returns an immutable Edit.
type EditBuilder struct {
	changes                map[document.URI][]lsp318.TextEdit
	annotations            map[string]lsp318.ChangeAnnotation
	metadata               *lsp318.WorkspaceEditMetadata
	documentChanges        []lsp318.WorkspaceEditDocumentChanges
	documentChangesPresent bool
}

// NewEditBuilder creates an empty EditBuilder.
func NewEditBuilder() *EditBuilder {
	return &EditBuilder{
		changes:     make(map[document.URI][]lsp318.TextEdit),
		annotations: make(map[string]lsp318.ChangeAnnotation),
	}
}

// AddChanges adds plain text edits for uri to changes. Adding the same
// normalized URI again appends edits in call order.
func (b *EditBuilder) AddChanges(uri string, edits ...lsp318.TextEdit) error {
	parsed, err := document.ParseURI(uri)
	if err != nil {
		return fmt.Errorf("%w: %q: %w", ErrInvalidEdit, uri, err)
	}
	cloned := make([]lsp318.TextEdit, len(edits))
	for i, edit := range edits {
		cloned[i] = cloneTextEdit(edit)
	}
	b.changes[parsed] = append(b.changes[parsed], cloned...)
	return nil
}

// AddTextDocumentEdit appends a versioned TextDocumentEdit operation in order.
// A nil version encodes a null version, skipping the version check on apply.
func (b *EditBuilder) AddTextDocumentEdit(uri string, version *int32, edits ...lsp318.TextDocumentEditEdits) error {
	parsed, err := document.ParseURI(uri)
	if err != nil {
		return fmt.Errorf("%w: %q: %w", ErrInvalidEdit, uri, err)
	}
	identifier := lsp318.OptionalVersionedTextDocumentIdentifier{URI: parsed.String(), Version: protocol.NullOf[int32]()}
	if version != nil {
		identifier.Version = protocol.Some(*version)
	}
	cloned := make([]lsp318.TextDocumentEditEdits, len(edits))
	for i, edit := range edits {
		validated, err := cloneTextDocumentEditEdits(edit)
		if err != nil {
			return fmt.Errorf("%w: text document edit %d: %w", ErrInvalidEdit, i, err)
		}
		cloned[i] = validated
	}
	b.documentChanges = append(b.documentChanges, lsp318.NewWorkspaceEditDocumentChangesFromTextDocumentEdit(lsp318.TextDocumentEdit{
		TextDocument: identifier,
		Edits:        cloned,
	}))
	b.documentChangesPresent = true
	return nil
}

// AddAnnotatedTextEdit appends a TextDocumentEdit containing one annotated
// text edit.
func (b *EditBuilder) AddAnnotatedTextEdit(uri string, version *int32, edit lsp318.AnnotatedTextEdit) error {
	return b.AddTextDocumentEdit(uri, version, lsp318.NewTextDocumentEditEditsFromAnnotatedTextEdit(cloneAnnotatedTextEdit(edit)))
}

// AddSnippetTextEdit appends a TextDocumentEdit containing one 3.18 snippet
// text edit. Encoding it under a profile without snippet support reports a
// profile error; applying it reports an unsupported-snippet error.
func (b *EditBuilder) AddSnippetTextEdit(uri string, version *int32, edit lsp318.SnippetTextEdit) error {
	return b.AddTextDocumentEdit(uri, version, lsp318.NewTextDocumentEditEditsFromSnippetTextEdit(cloneSnippetTextEdit(edit)))
}

// AddCreateFile appends a create file operation. An empty kind is filled with
// the LSP literal "create".
func (b *EditBuilder) AddCreateFile(uri string, options *lsp318.CreateFileOptions, annotationID *string) error {
	parsed, err := document.ParseURI(uri)
	if err != nil {
		return fmt.Errorf("%w: %q: %w", ErrInvalidEdit, uri, err)
	}
	b.documentChanges = append(b.documentChanges, lsp318.NewWorkspaceEditDocumentChangesFromCreateFile(lsp318.CreateFile{
		Kind:         "create",
		AnnotationID: clonePointer(annotationID),
		URI:          parsed.String(),
		Options:      cloneCreateFileOptions(options),
	}))
	b.documentChangesPresent = true
	return nil
}

// AddRenameFile appends a rename file or folder operation.
func (b *EditBuilder) AddRenameFile(oldURI, newURI string, options *lsp318.RenameFileOptions, annotationID *string) error {
	oldParsed, err := document.ParseURI(oldURI)
	if err != nil {
		return fmt.Errorf("%w: old URI %q: %w", ErrInvalidEdit, oldURI, err)
	}
	newParsed, err := document.ParseURI(newURI)
	if err != nil {
		return fmt.Errorf("%w: new URI %q: %w", ErrInvalidEdit, newURI, err)
	}
	b.documentChanges = append(b.documentChanges, lsp318.NewWorkspaceEditDocumentChangesFromRenameFile(lsp318.RenameFile{
		Kind:         "rename",
		AnnotationID: clonePointer(annotationID),
		OldURI:       oldParsed.String(),
		NewURI:       newParsed.String(),
		Options:      cloneRenameFileOptions(options),
	}))
	b.documentChangesPresent = true
	return nil
}

// AddDeleteFile appends a delete file or folder operation.
func (b *EditBuilder) AddDeleteFile(uri string, options *lsp318.DeleteFileOptions, annotationID *string) error {
	parsed, err := document.ParseURI(uri)
	if err != nil {
		return fmt.Errorf("%w: %q: %w", ErrInvalidEdit, uri, err)
	}
	b.documentChanges = append(b.documentChanges, lsp318.NewWorkspaceEditDocumentChangesFromDeleteFile(lsp318.DeleteFile{
		Kind:         "delete",
		AnnotationID: clonePointer(annotationID),
		URI:          parsed.String(),
		Options:      cloneDeleteFileOptions(options),
	}))
	b.documentChangesPresent = true
	return nil
}

// AddDocumentChange validates and appends one raw documentChanges operation.
func (b *EditBuilder) AddDocumentChange(operation lsp318.WorkspaceEditDocumentChanges) error {
	cloned, err := cloneDocumentChange(operation)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidEdit, err)
	}
	b.documentChanges = append(b.documentChanges, cloned)
	b.documentChangesPresent = true
	return nil
}

// AddAnnotation declares one change annotation usable by later operations.
func (b *EditBuilder) AddAnnotation(id string, annotation lsp318.ChangeAnnotation) error {
	if id == "" {
		return fmt.Errorf("%w: annotation id must not be empty", ErrInvalidAnnotation)
	}
	b.annotations[id] = cloneChangeAnnotation(annotation)
	return nil
}

// SetMetadata records optional 3.18 workspace edit apply metadata.
func (b *EditBuilder) SetMetadata(metadata *lsp318.WorkspaceEditMetadata) {
	b.metadata = cloneMetadata(metadata)
}

// Build validates annotation references and returns an immutable Edit.
func (b *EditBuilder) Build() (Edit, error) {
	edit := Edit{
		changes:                cloneChanges(b.changes),
		annotations:            cloneAnnotations(b.annotations),
		metadata:               cloneMetadata(b.metadata),
		documentChanges:        cloneDocumentChanges(b.documentChanges),
		documentChangesPresent: b.documentChangesPresent,
	}
	if err := validateEdit(&edit); err != nil {
		return Edit{}, err
	}
	return edit, nil
}

// EmptyEdit returns an immutable edit with no operations.
func EmptyEdit() Edit { return Edit{} }

// EditFromWorkspaceEdit validates and converts a generated LSP WorkspaceEdit.
func EditFromWorkspaceEdit(raw lsp318.WorkspaceEdit) (Edit, error) {
	edit := Edit{
		changes:         make(map[document.URI][]lsp318.TextEdit),
		annotations:     cloneAnnotations(raw.ChangeAnnotations),
		documentChanges: make([]lsp318.WorkspaceEditDocumentChanges, 0, len(raw.DocumentChanges)),
	}
	keys := make([]string, 0, len(raw.Changes))
	for key := range raw.Changes {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		parsed, err := document.ParseURI(key)
		if err != nil {
			return Edit{}, fmt.Errorf("%w: changes URI %q: %w", ErrInvalidEdit, key, err)
		}
		for _, textEdit := range raw.Changes[key] {
			edit.changes[parsed] = append(edit.changes[parsed], cloneTextEdit(textEdit))
		}
	}
	if raw.DocumentChanges != nil {
		edit.documentChangesPresent = true
		for i, operation := range raw.DocumentChanges {
			cloned, err := cloneDocumentChange(operation)
			if err != nil {
				return Edit{}, fmt.Errorf("%w: documentChanges %d: %w", ErrInvalidEdit, i, err)
			}
			edit.documentChanges = append(edit.documentChanges, cloned)
		}
	}
	if err := validateEdit(&edit); err != nil {
		return Edit{}, err
	}
	return edit, nil
}

// Changes returns a copy of the changes map.
func (e Edit) Changes() map[document.URI][]lsp318.TextEdit { return cloneChanges(e.changes) }

// DocumentChanges returns a copy of the ordered documentChanges operations.
func (e Edit) DocumentChanges() []lsp318.WorkspaceEditDocumentChanges {
	return cloneDocumentChanges(e.documentChanges)
}

// HasDocumentChanges reports whether documentChanges was present. When true,
// ApplyEdit ignores changes.
func (e Edit) HasDocumentChanges() bool { return e.documentChangesPresent }

// ChangeAnnotations returns a copy of the declared change annotations.
func (e Edit) ChangeAnnotations() map[string]lsp318.ChangeAnnotation {
	return cloneAnnotations(e.annotations)
}

// Metadata returns a copy of the optional apply metadata.
func (e Edit) Metadata() *lsp318.WorkspaceEditMetadata { return cloneMetadata(e.metadata) }

// WorkspaceEdit returns the generated WorkspaceEdit representation.
func (e Edit) WorkspaceEdit() lsp318.WorkspaceEdit {
	result := lsp318.WorkspaceEdit{}
	if len(e.changes) > 0 {
		result.Changes = make(map[string][]lsp318.TextEdit, len(e.changes))
		for uri, edits := range e.changes {
			result.Changes[uri.String()] = cloneTextEdits(edits)
		}
	}
	if e.documentChangesPresent {
		result.DocumentChanges = cloneDocumentChanges(e.documentChanges)
	}
	if len(e.annotations) > 0 {
		result.ChangeAnnotations = cloneAnnotations(e.annotations)
	}
	return result
}

// ApplyParams returns the generated ApplyWorkspaceEditParams, including
// optional label and 3.18 metadata.
func (e Edit) ApplyParams(label *string) lsp318.ApplyWorkspaceEditParams {
	return lsp318.ApplyWorkspaceEditParams{
		Label:    clonePointer(label),
		Edit:     e.WorkspaceEdit(),
		Metadata: cloneMetadata(e.metadata),
	}
}

// Encode encodes the WorkspaceEdit deterministically under profile. Unsupported
// 3.18 edit members, such as SnippetTextEdit without snippet support, return a
// profile error instead of being emitted illegally.
func (e Edit) Encode(profile protocol.Profile, caps *lsp318.ClientCapabilities) (jsontext.Value, error) {
	if !profile.Valid() {
		return nil, fmt.Errorf("%w: %w: %q", ErrInvalidEdit, protocol.ErrUnknownProfile, profile)
	}
	encoded, err := encodeProfileJSON(e.WorkspaceEdit(), profile, caps)
	if err != nil {
		return nil, err
	}
	var decoded lsp318.WorkspaceEdit
	if err := json.Unmarshal(encoded, &decoded, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("%w: profile output is not a valid WorkspaceEdit: %w", ErrInvalidEdit, err)
	}
	return encoded, nil
}

// EncodeApplyParams encodes ApplyWorkspaceEditParams deterministically under
// profile, applying profile gating to 3.18 metadata.
func (e Edit) EncodeApplyParams(profile protocol.Profile, caps *lsp318.ClientCapabilities, label *string) (jsontext.Value, error) {
	if !profile.Valid() {
		return nil, fmt.Errorf("%w: %w: %q", ErrInvalidEdit, protocol.ErrUnknownProfile, profile)
	}
	encoded, err := encodeProfileJSON(e.ApplyParams(label), profile, caps)
	if err != nil {
		return nil, err
	}
	var decoded lsp318.ApplyWorkspaceEditParams
	if err := json.Unmarshal(encoded, &decoded, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("%w: profile output is not a valid ApplyWorkspaceEditParams: %w", ErrInvalidEdit, err)
	}
	return encoded, nil
}

func encodeProfileJSON(value any, profile protocol.Profile, caps *lsp318.ClientCapabilities) (jsontext.Value, error) {
	options := []json.Options{json.Deterministic(true)}
	if marshalers := lsp318.ProfileMarshalers(profile, caps); marshalers != nil {
		options = append(options, json.WithMarshalers(marshalers))
	}
	encoded, err := json.Marshal(value, options...)
	if err != nil {
		return nil, err
	}
	return jsontext.Value(bytes.TrimSpace(encoded)), nil
}
