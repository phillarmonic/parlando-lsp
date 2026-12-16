package workspace

import (
	"fmt"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

func validateEdit(edit *Edit) error {
	for i, operation := range edit.documentChanges {
		if err := validateDocumentChange(operation, edit.annotations, i); err != nil {
			return err
		}
	}
	return nil
}

func validateDocumentChange(operation lsp318.WorkspaceEditDocumentChanges, annotations map[string]lsp318.ChangeAnnotation, index int) error {
	switch value := operation.Value.(type) {
	case lsp318.TextDocumentEdit:
		for editIndex, raw := range value.Edits {
			switch concrete := raw.Value.(type) {
			case lsp318.TextEdit:
			case lsp318.AnnotatedTextEdit:
				if err := requireAnnotation(concrete.AnnotationID, annotations, index, editIndex); err != nil {
					return err
				}
			case lsp318.SnippetTextEdit:
				if concrete.AnnotationID != nil {
					if err := requireAnnotation(*concrete.AnnotationID, annotations, index, editIndex); err != nil {
						return err
					}
				}
			default:
				return fmt.Errorf("%w: documentChanges %d edit %d has unsupported value %T", ErrInvalidEdit, index, editIndex, raw.Value)
			}
		}
		if _, err := document.ParseURI(value.TextDocument.URI); err != nil {
			return fmt.Errorf("%w: documentChanges %d URI %q: %w", ErrInvalidEdit, index, value.TextDocument.URI, err)
		}
	case lsp318.CreateFile:
		if value.Kind != "create" {
			return fmt.Errorf("%w: documentChanges %d create kind %q", ErrInvalidEdit, index, value.Kind)
		}
		if _, err := document.ParseURI(value.URI); err != nil {
			return fmt.Errorf("%w: documentChanges %d URI %q: %w", ErrInvalidEdit, index, value.URI, err)
		}
		if value.AnnotationID != nil {
			if err := requireAnnotation(*value.AnnotationID, annotations, index, -1); err != nil {
				return err
			}
		}
	case lsp318.RenameFile:
		if value.Kind != "rename" {
			return fmt.Errorf("%w: documentChanges %d rename kind %q", ErrInvalidEdit, index, value.Kind)
		}
		if _, err := document.ParseURI(value.OldURI); err != nil {
			return fmt.Errorf("%w: documentChanges %d old URI %q: %w", ErrInvalidEdit, index, value.OldURI, err)
		}
		if _, err := document.ParseURI(value.NewURI); err != nil {
			return fmt.Errorf("%w: documentChanges %d new URI %q: %w", ErrInvalidEdit, index, value.NewURI, err)
		}
		if value.AnnotationID != nil {
			if err := requireAnnotation(*value.AnnotationID, annotations, index, -1); err != nil {
				return err
			}
		}
	case lsp318.DeleteFile:
		if value.Kind != "delete" {
			return fmt.Errorf("%w: documentChanges %d delete kind %q", ErrInvalidEdit, index, value.Kind)
		}
		if _, err := document.ParseURI(value.URI); err != nil {
			return fmt.Errorf("%w: documentChanges %d URI %q: %w", ErrInvalidEdit, index, value.URI, err)
		}
		if value.AnnotationID != nil {
			if err := requireAnnotation(*value.AnnotationID, annotations, index, -1); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("%w: documentChanges %d has unsupported value %T", ErrInvalidEdit, index, operation.Value)
	}
	return nil
}

func requireAnnotation(id string, annotations map[string]lsp318.ChangeAnnotation, operation, edit int) error {
	if _, ok := annotations[id]; ok {
		return nil
	}
	if edit >= 0 {
		return fmt.Errorf("%w: documentChanges %d edit %d references %q", ErrMissingAnnotation, operation, edit, id)
	}
	return fmt.Errorf("%w: documentChanges %d references %q", ErrMissingAnnotation, operation, id)
}

func cloneDocumentChange(operation lsp318.WorkspaceEditDocumentChanges) (lsp318.WorkspaceEditDocumentChanges, error) {
	switch value := operation.Value.(type) {
	case lsp318.TextDocumentEdit:
		identifier := value.TextDocument
		parsed, err := document.ParseURI(identifier.URI)
		if err != nil {
			return lsp318.WorkspaceEditDocumentChanges{}, fmt.Errorf("URI %q: %w", identifier.URI, err)
		}
		identifier.URI = parsed.String()
		edits := make([]lsp318.TextDocumentEditEdits, len(value.Edits))
		for i, raw := range value.Edits {
			cloned, err := cloneTextDocumentEditEdits(raw)
			if err != nil {
				return lsp318.WorkspaceEditDocumentChanges{}, fmt.Errorf("edit %d: %w", i, err)
			}
			edits[i] = cloned
		}
		return lsp318.NewWorkspaceEditDocumentChangesFromTextDocumentEdit(lsp318.TextDocumentEdit{
			TextDocument: identifier,
			Edits:        edits,
		}), nil
	case lsp318.CreateFile:
		if value.Kind != "create" {
			return lsp318.WorkspaceEditDocumentChanges{}, fmt.Errorf("create kind %q", value.Kind)
		}
		parsed, err := document.ParseURI(value.URI)
		if err != nil {
			return lsp318.WorkspaceEditDocumentChanges{}, fmt.Errorf("URI %q: %w", value.URI, err)
		}
		value.URI = parsed.String()
		value.AnnotationID = clonePointer(value.AnnotationID)
		value.Options = cloneCreateFileOptions(value.Options)
		return lsp318.NewWorkspaceEditDocumentChangesFromCreateFile(value), nil
	case lsp318.RenameFile:
		if value.Kind != "rename" {
			return lsp318.WorkspaceEditDocumentChanges{}, fmt.Errorf("rename kind %q", value.Kind)
		}
		oldParsed, err := document.ParseURI(value.OldURI)
		if err != nil {
			return lsp318.WorkspaceEditDocumentChanges{}, fmt.Errorf("old URI %q: %w", value.OldURI, err)
		}
		newParsed, err := document.ParseURI(value.NewURI)
		if err != nil {
			return lsp318.WorkspaceEditDocumentChanges{}, fmt.Errorf("new URI %q: %w", value.NewURI, err)
		}
		value.OldURI = oldParsed.String()
		value.NewURI = newParsed.String()
		value.AnnotationID = clonePointer(value.AnnotationID)
		value.Options = cloneRenameFileOptions(value.Options)
		return lsp318.NewWorkspaceEditDocumentChangesFromRenameFile(value), nil
	case lsp318.DeleteFile:
		if value.Kind != "delete" {
			return lsp318.WorkspaceEditDocumentChanges{}, fmt.Errorf("delete kind %q", value.Kind)
		}
		parsed, err := document.ParseURI(value.URI)
		if err != nil {
			return lsp318.WorkspaceEditDocumentChanges{}, fmt.Errorf("URI %q: %w", value.URI, err)
		}
		value.URI = parsed.String()
		value.AnnotationID = clonePointer(value.AnnotationID)
		value.Options = cloneDeleteFileOptions(value.Options)
		return lsp318.NewWorkspaceEditDocumentChangesFromDeleteFile(value), nil
	default:
		return lsp318.WorkspaceEditDocumentChanges{}, fmt.Errorf("unsupported operation value %T", operation.Value)
	}
}

func cloneTextDocumentEditEdits(raw lsp318.TextDocumentEditEdits) (lsp318.TextDocumentEditEdits, error) {
	switch value := raw.Value.(type) {
	case lsp318.TextEdit:
		return lsp318.NewTextDocumentEditEditsFromTextEdit(cloneTextEdit(value)), nil
	case lsp318.AnnotatedTextEdit:
		return lsp318.NewTextDocumentEditEditsFromAnnotatedTextEdit(cloneAnnotatedTextEdit(value)), nil
	case lsp318.SnippetTextEdit:
		return lsp318.NewTextDocumentEditEditsFromSnippetTextEdit(cloneSnippetTextEdit(value)), nil
	default:
		return lsp318.TextDocumentEditEdits{}, fmt.Errorf("unsupported edit value %T", raw.Value)
	}
}

func cloneChanges(changes map[document.URI][]lsp318.TextEdit) map[document.URI][]lsp318.TextEdit {
	if len(changes) == 0 {
		return nil
	}
	cloned := make(map[document.URI][]lsp318.TextEdit, len(changes))
	for uri, edits := range changes {
		cloned[uri] = cloneTextEdits(edits)
	}
	return cloned
}

func cloneTextEdits(edits []lsp318.TextEdit) []lsp318.TextEdit {
	if edits == nil {
		return nil
	}
	cloned := make([]lsp318.TextEdit, len(edits))
	for i, edit := range edits {
		cloned[i] = cloneTextEdit(edit)
	}
	return cloned
}

func cloneTextEdit(edit lsp318.TextEdit) lsp318.TextEdit {
	return lsp318.TextEdit{Range: edit.Range, NewText: edit.NewText}
}

func cloneAnnotatedTextEdit(edit lsp318.AnnotatedTextEdit) lsp318.AnnotatedTextEdit {
	return lsp318.AnnotatedTextEdit{Range: edit.Range, NewText: edit.NewText, AnnotationID: edit.AnnotationID}
}

func cloneSnippetTextEdit(edit lsp318.SnippetTextEdit) lsp318.SnippetTextEdit {
	return lsp318.SnippetTextEdit{
		Range:        edit.Range,
		Snippet:      edit.Snippet,
		AnnotationID: clonePointer(edit.AnnotationID),
	}
}

func cloneDocumentChanges(changes []lsp318.WorkspaceEditDocumentChanges) []lsp318.WorkspaceEditDocumentChanges {
	if changes == nil {
		return nil
	}
	cloned := make([]lsp318.WorkspaceEditDocumentChanges, 0, len(changes))
	for _, change := range changes {
		if clonedChange, err := cloneDocumentChange(change); err == nil {
			cloned = append(cloned, clonedChange)
		} else {
			cloned = append(cloned, change)
		}
	}
	return cloned
}

func cloneAnnotations(annotations map[string]lsp318.ChangeAnnotation) map[string]lsp318.ChangeAnnotation {
	if len(annotations) == 0 {
		return nil
	}
	cloned := make(map[string]lsp318.ChangeAnnotation, len(annotations))
	for id, annotation := range annotations {
		cloned[id] = cloneChangeAnnotation(annotation)
	}
	return cloned
}

func cloneChangeAnnotation(annotation lsp318.ChangeAnnotation) lsp318.ChangeAnnotation {
	return lsp318.ChangeAnnotation{
		Label:             annotation.Label,
		NeedsConfirmation: clonePointer(annotation.NeedsConfirmation),
		Description:       clonePointer(annotation.Description),
	}
}

func cloneMetadata(metadata *lsp318.WorkspaceEditMetadata) *lsp318.WorkspaceEditMetadata {
	if metadata == nil {
		return nil
	}
	return &lsp318.WorkspaceEditMetadata{IsRefactoring: clonePointer(metadata.IsRefactoring)}
}

func cloneCreateFileOptions(options *lsp318.CreateFileOptions) *lsp318.CreateFileOptions {
	if options == nil {
		return nil
	}
	return &lsp318.CreateFileOptions{
		Overwrite:      clonePointer(options.Overwrite),
		IgnoreIfExists: clonePointer(options.IgnoreIfExists),
	}
}

func cloneRenameFileOptions(options *lsp318.RenameFileOptions) *lsp318.RenameFileOptions {
	if options == nil {
		return nil
	}
	return &lsp318.RenameFileOptions{
		Overwrite:      clonePointer(options.Overwrite),
		IgnoreIfExists: clonePointer(options.IgnoreIfExists),
	}
}

func cloneDeleteFileOptions(options *lsp318.DeleteFileOptions) *lsp318.DeleteFileOptions {
	if options == nil {
		return nil
	}
	return &lsp318.DeleteFileOptions{
		Recursive:         clonePointer(options.Recursive),
		IgnoreIfNotExists: clonePointer(options.IgnoreIfNotExists),
	}
}

func clonePointer[T any](value *T) *T {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}
