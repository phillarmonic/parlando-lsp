package codeaction

import (
	"fmt"
	"slices"
	"strings"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
	"github.com/phillarmonic/parlando-lsp/server"
	"github.com/phillarmonic/parlando-lsp/workspace"
)

func prepareResult(snapshot *document.Snapshot, session *server.Session, capabilities lsp318.ClientCapabilities, index int, result lsp318.TextDocumentCodeActionResult) (lsp318.TextDocumentCodeActionResult, error) {
	switch value := result.Value.(type) {
	case lsp318.Command:
		validated, field, err := validateCommand(value)
		if err != nil {
			return lsp318.TextDocumentCodeActionResult{}, &ValidationError{
				Index: index,
				Field: "command." + field,
				Cause: err,
			}
		}
		return lsp318.NewTextDocumentCodeActionResultFromCommand(validated), nil
	case lsp318.CodeAction:
		shaped, field, err := prepareCodeAction(session, snapshot, capabilities, value)
		if err != nil {
			return lsp318.TextDocumentCodeActionResult{}, &ValidationError{
				Index: index,
				Field: field,
				Cause: err,
			}
		}
		return lsp318.NewTextDocumentCodeActionResultFromCodeAction(shaped), nil
	default:
		return lsp318.TextDocumentCodeActionResult{}, &ValidationError{
			Index: index,
			Field: "result",
			Cause: ErrInvalidResult,
		}
	}
}

func prepareCodeAction(session *server.Session, snapshot *document.Snapshot, capabilities lsp318.ClientCapabilities, action lsp318.CodeAction) (lsp318.CodeAction, string, error) {
	if strings.TrimSpace(action.Title) == "" {
		return action, "title", fmt.Errorf("%w: title must not be empty", ErrInvalidCodeAction)
	}
	shaped := action
	if action.Kind != nil {
		kind := *action.Kind
		shaped.Kind = &kind
	}
	if action.IsPreferred != nil {
		preferred := *action.IsPreferred
		shaped.IsPreferred = &preferred
	}
	if action.Disabled != nil {
		disabled := *action.Disabled
		shaped.Disabled = &disabled
	}
	if action.Diagnostics != nil {
		shaped.Diagnostics = slices.Clone(action.Diagnostics)
		for index, diagnostic := range action.Diagnostics {
			if err := validateDiagnostic(session, snapshot, diagnostic); err != nil {
				return action, fmt.Sprintf("diagnostics[%d]", index), err
			}
		}
	}
	for _, tag := range action.Tags {
		if !tag.Valid() {
			return action, "tags", fmt.Errorf("%w: tag %d is not a valid CodeActionTag", ErrInvalidCodeAction, tag)
		}
	}
	if action.Edit != nil {
		edit, editErr := workspace.EditFromWorkspaceEdit(*action.Edit)
		if editErr != nil {
			return action, "edit", fmt.Errorf("%w: %w", ErrInvalidWorkspaceEdit, editErr)
		}
		if validateErr := validateWorkspaceEdit(session, snapshot, edit); validateErr != nil {
			return action, "edit", validateErr
		}
		normalized := edit.WorkspaceEdit()
		shaped.Edit = &normalized
	}
	if action.Command != nil {
		validated, field, commandErr := validateCommand(*action.Command)
		if commandErr != nil {
			return action, "command." + field, commandErr
		}
		shaped.Command = &validated
	}
	codeActionCaps := clientCodeActionCapabilities(capabilities)
	if !boolValue(codeActionCaps.disabledSupport()) {
		shaped.Disabled = nil
	}
	if !boolValue(codeActionCaps.isPreferredSupport()) {
		shaped.IsPreferred = nil
	}
	if !boolValue(codeActionCaps.dataSupport()) {
		shaped.Data = lsp318.LSPAny{}
	} else if !action.Data.IsZero() {
		shaped.Data = action.Data.Clone()
	}
	shaped.Tags = codeActionCaps.shapeTags(action.Tags)
	return shaped, "", nil
}

func validateCommand(command lsp318.Command) (lsp318.Command, string, error) {
	if strings.TrimSpace(command.Title) == "" {
		return lsp318.Command{}, "title", fmt.Errorf("%w: command title must not be empty", ErrInvalidCodeAction)
	}
	if strings.TrimSpace(command.Command) == "" {
		return lsp318.Command{}, "command", fmt.Errorf("%w: command identifier must not be empty", ErrInvalidCodeAction)
	}
	return cloneCommand(command), "", nil
}

func validateWorkspaceEdit(session *server.Session, source *document.Snapshot, edit workspace.Edit) error {
	changes := edit.Changes()
	uris := make([]document.URI, 0, len(changes))
	for uri := range changes {
		uris = append(uris, uri)
	}
	slices.SortFunc(uris, func(left, right document.URI) int {
		return strings.Compare(left.String(), right.String())
	})
	for _, uri := range uris {
		if err := validateDocumentEdits(session, source, uri, changes[uri]); err != nil {
			return fmt.Errorf("%w: changes[%s]: %w", ErrInvalidEdit, uri.String(), err)
		}
	}
	for index, operation := range edit.DocumentChanges() {
		textDocumentEdit, ok := operation.Value.(lsp318.TextDocumentEdit)
		if !ok {
			continue
		}
		uri, parseErr := document.ParseURI(textDocumentEdit.TextDocument.URI)
		if parseErr != nil {
			return fmt.Errorf("%w: documentChanges[%d]: %w", ErrInvalidEdit, index, parseErr)
		}
		edits := make([]lsp318.TextEdit, 0, len(textDocumentEdit.Edits))
		for editIndex, raw := range textDocumentEdit.Edits {
			switch concrete := raw.Value.(type) {
			case lsp318.TextEdit:
				edits = append(edits, concrete)
			case lsp318.AnnotatedTextEdit:
				edits = append(edits, lsp318.TextEdit{Range: concrete.Range, NewText: concrete.NewText})
			case lsp318.SnippetTextEdit:
				edits = append(edits, lsp318.TextEdit{Range: concrete.Range, NewText: concrete.Snippet.Value})
			default:
				return fmt.Errorf("%w: documentChanges[%d] edit %d has unsupported value %T", ErrInvalidEdit, index, editIndex, raw.Value)
			}
		}
		if err := validateDocumentEdits(session, source, uri, edits); err != nil {
			return fmt.Errorf("%w: documentChanges[%d]: %w", ErrInvalidEdit, index, err)
		}
	}
	return nil
}

func validateDocumentEdits(session *server.Session, source *document.Snapshot, uri document.URI, edits []lsp318.TextEdit) error {
	var target *document.Snapshot
	switch {
	case source != nil && uri.Equal(source.URI()):
		target = source
	case session != nil:
		if snapshot, ok := session.Snapshot(uri.String()); ok {
			target = snapshot
		}
	}
	if target != nil {
		_, err := document.RenameEdits(target, edits)
		return err
	}
	_, err := validateSyntacticEdits(edits)
	return err
}

func validateSyntacticEdits(edits []lsp318.TextEdit) ([]lsp318.TextEdit, error) {
	for index, edit := range edits {
		if document.ComparePositions(edit.Range.End, edit.Range.Start) < 0 {
			return nil, &document.EditError{
				Index:  index,
				Range:  edit.Range,
				Reason: "invalid range",
				Cause: &document.RangeError{
					Start:  edit.Range.Start,
					End:    edit.Range.End,
					Reason: "end before start",
				},
			}
		}
	}
	type indexedEdit struct {
		edit  lsp318.TextEdit
		index int
	}
	sorted := make([]indexedEdit, len(edits))
	for index, edit := range edits {
		sorted[index] = indexedEdit{index: index, edit: edit}
	}
	slices.SortStableFunc(sorted, func(left, right indexedEdit) int {
		if order := document.ComparePositions(left.edit.Range.Start, right.edit.Range.Start); order != 0 {
			return order
		}
		leftInsert := left.edit.Range.Start == left.edit.Range.End
		rightInsert := right.edit.Range.Start == right.edit.Range.End
		if leftInsert != rightInsert {
			if leftInsert {
				return -1
			}
			return 1
		}
		return left.index - right.index
	})
	previous := -1
	for index := range sorted {
		if previous >= 0 {
			prev := sorted[previous]
			if document.ComparePositions(prev.edit.Range.End, sorted[index].edit.Range.Start) > 0 {
				return nil, &document.EditError{
					Index:      sorted[index].index,
					OtherIndex: prev.index,
					Range:      sorted[index].edit.Range,
					OtherRange: prev.edit.Range,
					Reason:     "overlapping ranges",
					Cause:      document.ErrOverlappingEdits,
				}
			}
		}
		if sorted[index].edit.Range.End != sorted[index].edit.Range.Start {
			previous = index
		}
	}
	if edits == nil {
		return []lsp318.TextEdit{}, nil
	}
	return slices.Clone(edits), nil
}

func validateDiagnostic(session *server.Session, source *document.Snapshot, diagnostic lsp318.Diagnostic) error {
	if source != nil {
		if err := source.ValidateRange(diagnostic.Range); err != nil {
			return err
		}
	} else if document.ComparePositions(diagnostic.Range.End, diagnostic.Range.Start) < 0 {
		return &document.RangeError{
			Start:  diagnostic.Range.Start,
			End:    diagnostic.Range.End,
			Reason: "end before start",
		}
	}
	if diagnostic.Severity != nil && !diagnostic.Severity.Valid() {
		return fmt.Errorf("%w: severity %d is not valid", ErrInvalidCodeAction, *diagnostic.Severity)
	}
	for _, tag := range diagnostic.Tags {
		if !tag.Valid() {
			return fmt.Errorf("%w: diagnostic tag %d is not valid", ErrInvalidCodeAction, tag)
		}
	}
	for index, related := range diagnostic.RelatedInformation {
		uri, err := document.ParseURI(related.Location.URI)
		if err != nil {
			return fmt.Errorf("relatedInformation[%d]: %w", index, err)
		}
		var target *document.Snapshot
		switch {
		case source != nil && uri.Equal(source.URI()):
			target = source
		case session != nil:
			if snapshot, ok := session.Snapshot(uri.String()); ok {
				target = snapshot
			}
		}
		if target != nil {
			if rangeErr := target.ValidateRange(related.Location.Range); rangeErr != nil {
				return fmt.Errorf("relatedInformation[%d]: %w", index, rangeErr)
			}
		} else if document.ComparePositions(related.Location.Range.End, related.Location.Range.Start) < 0 {
			return fmt.Errorf("relatedInformation[%d]: %w", index, &document.RangeError{
				Start:  related.Location.Range.Start,
				End:    related.Location.Range.End,
				Reason: "end before start",
			})
		}
	}
	return nil
}

func clientCodeActionCapabilities(capabilities lsp318.ClientCapabilities) *codeActionClientCapabilities {
	if capabilities.TextDocument == nil {
		return nil
	}
	return &codeActionClientCapabilities{capabilities: capabilities.TextDocument.CodeAction}
}

type codeActionClientCapabilities struct {
	capabilities *lsp318.CodeActionClientCapabilities
}

func (c *codeActionClientCapabilities) disabledSupport() *bool {
	if c == nil || c.capabilities == nil {
		return nil
	}
	return c.capabilities.DisabledSupport
}

func (c *codeActionClientCapabilities) isPreferredSupport() *bool {
	if c == nil || c.capabilities == nil {
		return nil
	}
	return c.capabilities.IsPreferredSupport
}

func (c *codeActionClientCapabilities) dataSupport() *bool {
	if c == nil || c.capabilities == nil {
		return nil
	}
	return c.capabilities.DataSupport
}

func (c *codeActionClientCapabilities) tagSupport() *lsp318.CodeActionTagOptions {
	if c == nil || c.capabilities == nil {
		return nil
	}
	return c.capabilities.TagSupport
}

func (c *codeActionClientCapabilities) shapeTags(tags []lsp318.CodeActionTag) []lsp318.CodeActionTag {
	tagSupport := c.tagSupport()
	if len(tags) == 0 || tagSupport == nil {
		return nil
	}
	allowed := tagSupport.ValueSet
	if len(allowed) == 0 {
		return nil
	}
	kept := make([]lsp318.CodeActionTag, 0, len(tags))
	for _, tag := range tags {
		if slices.Contains(allowed, tag) {
			kept = append(kept, tag)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

func boolValue(value *bool) bool {
	return value != nil && *value
}
