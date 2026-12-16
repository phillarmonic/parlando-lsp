package workspace

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/phillarmonic/parlando-lsp/document"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

func applyCreateFile(draft *draftState, operation lsp318.CreateFile) error {
	if err := recordAnnotation(draft, operation.AnnotationID); err != nil {
		return err
	}
	parsed, key, err := parseResourceURI(operation.URI)
	if err != nil {
		return err
	}
	directory := parsed.IsFile() && strings.HasSuffix(parsed.Path(), "/")
	exists := draft.fileExists(key) || draft.dirExists(key)
	if exists {
		overwrite := operation.Options != nil && operation.Options.Overwrite != nil && *operation.Options.Overwrite
		ignore := operation.Options != nil && operation.Options.IgnoreIfExists != nil && *operation.Options.IgnoreIfExists
		if !overwrite {
			if ignore {
				draft.operations = append(draft.operations, AppliedOperation{
					Kind:    OperationCreate,
					URI:     parsed.String(),
					Skipped: true,
				})
				return nil
			}
			return fmt.Errorf("%w: %s", ErrFileExists, parsed.String())
		}
		draft.removeSubtree(key)
	}
	if directory {
		draft.dirs[key] = struct{}{}
	} else {
		draft.files[key] = ""
	}
	draft.operations = append(draft.operations, AppliedOperation{Kind: OperationCreate, URI: parsed.String()})
	return nil
}

func applyRenameFile(draft *draftState, operation lsp318.RenameFile) error {
	if err := recordAnnotation(draft, operation.AnnotationID); err != nil {
		return err
	}
	oldParsed, oldKey, err := parseResourceURI(operation.OldURI)
	if err != nil {
		return err
	}
	newParsed, newKey, err := parseResourceURI(operation.NewURI)
	if err != nil {
		return err
	}
	sourceFile := draft.fileExists(oldKey)
	sourceDir := draft.dirExists(oldKey)
	if !sourceFile && !sourceDir {
		return fmt.Errorf("%w: %s", ErrFileNotFound, oldParsed.String())
	}
	if oldKey == newKey {
		draft.operations = append(draft.operations, AppliedOperation{
			Kind:    OperationRename,
			URI:     newParsed.String(),
			OldURI:  oldParsed.String(),
			NewURI:  newParsed.String(),
			Skipped: true,
		})
		return nil
	}
	if strings.HasPrefix(newKey, oldKey+"/") || strings.HasPrefix(oldKey, newKey+"/") {
		return fmt.Errorf("%w: cannot rename %s to %s", ErrInvalidEdit, oldParsed.String(), newParsed.String())
	}
	if draft.fileExists(newKey) || draft.dirExists(newKey) {
		overwrite := operation.Options != nil && operation.Options.Overwrite != nil && *operation.Options.Overwrite
		ignore := operation.Options != nil && operation.Options.IgnoreIfExists != nil && *operation.Options.IgnoreIfExists
		if !overwrite {
			if ignore {
				draft.operations = append(draft.operations, AppliedOperation{
					Kind:    OperationRename,
					URI:     newParsed.String(),
					OldURI:  oldParsed.String(),
					NewURI:  newParsed.String(),
					Skipped: true,
				})
				return nil
			}
			return fmt.Errorf("%w: %s", ErrFileExists, newParsed.String())
		}
		draft.removeSubtree(newKey)
	}
	if sourceDir && !sourceFile {
		if err := draft.moveSubtree(oldKey, newKey); err != nil {
			return err
		}
	} else {
		if err := draft.moveFile(oldKey, newKey, newParsed); err != nil {
			return err
		}
	}
	draft.operations = append(draft.operations, AppliedOperation{
		Kind:   OperationRename,
		URI:    newParsed.String(),
		OldURI: oldParsed.String(),
		NewURI: newParsed.String(),
	})
	return nil
}

func applyDeleteFile(draft *draftState, operation lsp318.DeleteFile) error {
	if err := recordAnnotation(draft, operation.AnnotationID); err != nil {
		return err
	}
	parsed, key, err := parseResourceURI(operation.URI)
	if err != nil {
		return err
	}
	existsFile := draft.fileExists(key)
	existsDir := draft.dirExists(key)
	if !existsFile && !existsDir {
		ignore := operation.Options != nil && operation.Options.IgnoreIfNotExists != nil && *operation.Options.IgnoreIfNotExists
		if ignore {
			draft.operations = append(draft.operations, AppliedOperation{
				Kind:    OperationDelete,
				URI:     parsed.String(),
				Skipped: true,
			})
			return nil
		}
		return fmt.Errorf("%w: %s", ErrFileNotFound, parsed.String())
	}
	if existsDir && !existsFile {
		recursive := operation.Options != nil && operation.Options.Recursive != nil && *operation.Options.Recursive
		if !recursive && draft.directoryHasEntries(key) {
			return fmt.Errorf("%w: %s", ErrDirectoryNotEmpty, parsed.String())
		}
	}
	draft.removeSubtree(key)
	draft.operations = append(draft.operations, AppliedOperation{Kind: OperationDelete, URI: parsed.String()})
	return nil
}

func (d *draftState) useAnnotation(id string) error {
	annotation, ok := d.annotations[id]
	if !ok {
		return fmt.Errorf("%w: %q", ErrMissingAnnotation, id)
	}
	if _, seen := d.used[id]; seen {
		return nil
	}
	d.used[id] = struct{}{}
	d.usedList = append(d.usedList, UsedAnnotation{ID: id, Annotation: cloneChangeAnnotation(annotation)})
	return nil
}

func recordAnnotation(draft *draftState, id *string) error {
	if id == nil {
		return nil
	}
	return draft.useAnnotation(*id)
}

func (d *draftState) fileExists(key string) bool {
	if _, ok := d.files[key]; ok {
		return true
	}
	_, ok := d.open[key]
	return ok
}

func (d *draftState) dirExists(key string) bool {
	if _, ok := d.dirs[key]; ok {
		return true
	}
	prefix := key + "/"
	for fileKey := range d.files {
		if strings.HasPrefix(fileKey, prefix) {
			return true
		}
	}
	for openKey := range d.open {
		if strings.HasPrefix(openKey, prefix) {
			return true
		}
	}
	return false
}

func (d *draftState) directoryHasEntries(key string) bool {
	prefix := key + "/"
	for fileKey := range d.files {
		if strings.HasPrefix(fileKey, prefix) {
			return true
		}
	}
	for openKey := range d.open {
		if strings.HasPrefix(openKey, prefix) {
			return true
		}
	}
	for dirKey := range d.dirs {
		if strings.HasPrefix(dirKey, prefix) {
			return true
		}
	}
	return false
}

func (d *draftState) removeSubtree(key string) {
	prefix := key + "/"
	delete(d.files, key)
	delete(d.open, key)
	delete(d.dirs, key)
	for fileKey := range d.files {
		if strings.HasPrefix(fileKey, prefix) {
			delete(d.files, fileKey)
		}
	}
	for openKey := range d.open {
		if strings.HasPrefix(openKey, prefix) {
			delete(d.open, openKey)
		}
	}
	for dirKey := range d.dirs {
		if strings.HasPrefix(dirKey, prefix) {
			delete(d.dirs, dirKey)
		}
	}
}

func (d *draftState) moveFile(oldKey, newKey string, newParsed document.URI) error {
	content, hasFile := d.files[oldKey]
	record, hasOpen := d.open[oldKey]
	var snapshot *document.Snapshot
	var err error
	if hasOpen {
		snapshot, err = document.NewSnapshot(newParsed, record.doc.Snapshot.Version(), record.doc.Snapshot.Text(), record.doc.Snapshot.Encoding())
		if err != nil {
			return err
		}
	}
	if hasFile {
		d.files[newKey] = content
		delete(d.files, oldKey)
	}
	if hasOpen {
		record.doc.URI = newParsed
		record.doc.Snapshot = snapshot
		d.open[newKey] = record
		delete(d.open, oldKey)
	}
	return nil
}

func (d *draftState) moveSubtree(oldKey, newKey string) error {
	oldPrefix := oldKey + "/"
	fileKeys := make([]string, 0)
	for key := range d.files {
		if key == oldKey || strings.HasPrefix(key, oldPrefix) {
			fileKeys = append(fileKeys, key)
		}
	}
	slices.Sort(fileKeys)
	for _, key := range fileKeys {
		content := d.files[key]
		delete(d.files, key)
		d.files[newKey+strings.TrimPrefix(key, oldKey)] = content
	}
	dirKeys := make([]string, 0)
	for key := range d.dirs {
		if key == oldKey || strings.HasPrefix(key, oldPrefix) {
			dirKeys = append(dirKeys, key)
		}
	}
	slices.Sort(dirKeys)
	for _, key := range dirKeys {
		delete(d.dirs, key)
		d.dirs[newKey+strings.TrimPrefix(key, oldKey)] = struct{}{}
	}
	openKeys := make([]string, 0)
	for key := range d.open {
		if key == oldKey || strings.HasPrefix(key, oldPrefix) {
			openKeys = append(openKeys, key)
		}
	}
	slices.Sort(openKeys)
	for _, key := range openKeys {
		record := d.open[key]
		delete(d.open, key)
		targetKey := newKey + strings.TrimPrefix(key, oldKey)
		targetURI, err := document.ParseURI(targetKey)
		if err != nil {
			return err
		}
		snapshot, err := document.NewSnapshot(targetURI, record.doc.Snapshot.Version(), record.doc.Snapshot.Text(), record.doc.Snapshot.Encoding())
		if err != nil {
			return err
		}
		record.doc.URI = targetURI
		record.doc.Snapshot = snapshot
		d.open[resourceKey(targetURI)] = record
	}
	return nil
}

func finalizeOpenVersions(draft *draftState) error {
	for key, record := range draft.open {
		if !record.dirty {
			continue
		}
		next, err := nextVersion(record.doc.Snapshot.Version())
		if err != nil {
			return &ApplyError{Cause: err, URI: key, Kind: string(OperationEdit), Operation: 0}
		}
		snapshot, err := document.NewSnapshot(record.doc.URI, next, record.doc.Snapshot.Text(), record.doc.Snapshot.Encoding())
		if err != nil {
			return &ApplyError{Cause: err, URI: key, Kind: string(OperationEdit), Operation: 0}
		}
		record.doc.Snapshot = snapshot
		record.dirty = false
		draft.open[key] = record
	}
	return nil
}

func nextVersion(version int32) (int32, error) {
	if version == math.MaxInt32 {
		return 0, fmt.Errorf("%w: %d", ErrInvalidVersion, version)
	}
	return version + 1, nil
}

func parseResourceURI(uri string) (document.URI, string, error) {
	parsed, err := document.ParseURI(uri)
	if err != nil {
		return document.URI{}, "", err
	}
	return parsed, resourceKey(parsed), nil
}

func resourceKey(uri document.URI) string {
	text := uri.String()
	if uri.IsFile() && uri.Path() != "/" && strings.HasSuffix(text, "/") {
		return strings.TrimSuffix(text, "/")
	}
	return text
}

func describeOperation(operation lsp318.WorkspaceEditDocumentChanges) (kind, uri string) {
	switch value := operation.Value.(type) {
	case lsp318.TextDocumentEdit:
		return string(OperationEdit), value.TextDocument.URI
	case lsp318.CreateFile:
		return string(OperationCreate), value.URI
	case lsp318.RenameFile:
		return string(OperationRename), value.NewURI
	case lsp318.DeleteFile:
		return string(OperationDelete), value.URI
	default:
		return "operation", ""
	}
}
