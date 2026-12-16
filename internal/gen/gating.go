package gen

import (
	"errors"
	"fmt"
	"strings"

	"github.com/phillarmonic/parlando-lsp/internal/metamodel"
)

// gatingEntry is the reviewed compatible-profile decision for one delta entry.
// Exactly one of ClientCapability (a dotted client capability path) or Ungated
// is set. Ungated additions are never emitted under ProfileCompatible.
type gatingEntry struct {
	ClientCapability string
	Rationale        string
	Ungated          bool
}

// reviewedGating is the reviewed gating table. It maps every structural delta
// entry to the client capability that governs it, or
// marks it ungated. Method rows use the descriptor's clientCapability path;
// workspace/textDocumentContent/refresh has none in the metaModel and is
// reviewed under the workspace.textDocumentContent feature capability.
var reviewedGating = map[string]gatingEntry{
	"method:workspace/textDocumentContent": {
		ClientCapability: "workspace.textDocumentContent",
		Rationale:        "descriptor clientCapability for the new request",
	},
	"method:workspace/textDocumentContent/refresh": {
		ClientCapability: "workspace.textDocumentContent",
		Rationale:        "server refresh belongs to the workspace.textDocumentContent capability; metaModel leaves the method clientCapability empty",
	},
	"property:ApplyWorkspaceEditParams.metadata": {
		ClientCapability: "workspace.workspaceEdit.metadataSupport",
		Rationale:        "metadata is only valid when the client supports WorkspaceEditMetadata",
	},
	"property:ClientSignatureInformationOptions.noActiveParameterSupport": {
		ClientCapability: "textDocument.signatureHelp.signatureInformation.noActiveParameterSupport",
		Rationale:        "the client advertises null activeParameter support through this property",
	},
	"property:CodeAction.tags": {
		ClientCapability: "textDocument.codeAction.tagSupport",
		Rationale:        "code action tags are guarded by the client tagSupport capability",
	},
	"property:CodeActionClientCapabilities.documentationSupport": {
		ClientCapability: "textDocument.codeAction.documentationSupport",
		Rationale:        "client capability declaration for code action documentation",
	},
	"property:CodeActionClientCapabilities.tagSupport": {
		ClientCapability: "textDocument.codeAction.tagSupport",
		Rationale:        "client capability declaration for code action tags",
	},
	"property:CodeActionOptions.documentation": {
		ClientCapability: "textDocument.codeAction.documentationSupport",
		Rationale:        "static code action documentation requires the client documentation capability",
	},
	"property:CodeActionRegistrationOptions.documentation": {
		ClientCapability: "textDocument.codeAction.documentationSupport",
		Rationale:        "static code action documentation requires the client documentation capability",
	},
	"property:CodeLensClientCapabilities.resolveSupport": {
		ClientCapability: "textDocument.codeLens.resolveSupport",
		Rationale:        "client capability declaration for code lens resolve support",
	},
	"property:Command.tooltip": {
		Rationale: "documented ungated 3.18 addition; it has no governing client capability",
		Ungated:   true,
	},
	"property:CompletionList.applyKind": {
		ClientCapability: "textDocument.completion.completionList.applyKindSupport",
		Rationale:        "servers may return applyKind only when the client advertises applyKindSupport",
	},
	"property:CompletionListCapabilities.applyKindSupport": {
		ClientCapability: "textDocument.completion.completionList.applyKindSupport",
		Rationale:        "client capability declaration for completion list applyKind",
	},
	"property:DiagnosticClientCapabilities.codeDescriptionSupport": {
		ClientCapability: "textDocument.diagnostic.codeDescriptionSupport",
		Rationale:        "client capability declaration for diagnostic code descriptions",
	},
	"property:DiagnosticClientCapabilities.dataSupport": {
		ClientCapability: "textDocument.diagnostic.dataSupport",
		Rationale:        "client capability declaration for diagnostic data preservation",
	},
	"property:DiagnosticClientCapabilities.markupMessageSupport": {
		ClientCapability: "textDocument.diagnostic.markupMessageSupport",
		Rationale:        "client capability declaration for MarkupContent diagnostic messages",
	},
	"property:DiagnosticClientCapabilities.relatedInformation": {
		ClientCapability: "textDocument.diagnostic.relatedInformation",
		Rationale:        "client capability declaration for related diagnostic information",
	},
	"property:DiagnosticClientCapabilities.tagSupport": {
		ClientCapability: "textDocument.diagnostic.tagSupport",
		Rationale:        "client capability declaration for diagnostic tags",
	},
	"property:InlayHintParams.partialResultToken": {
		ClientCapability: "textDocument.inlayHint",
		Rationale:        "partial-result tokens for inlay hints are governed by the inlayHint method capability",
	},
	"property:InlineCompletionParams.partialResultToken": {
		ClientCapability: "textDocument.inlineCompletion",
		Rationale:        "partial-result tokens for inline completions are governed by the inlineCompletion method capability",
	},
	"property:InlineValueParams.partialResultToken": {
		ClientCapability: "textDocument.inlineValue",
		Rationale:        "partial-result tokens for inline values are governed by the inlineValue method capability",
	},
	"property:TextDocumentClientCapabilities.filters": {
		ClientCapability: "textDocument.filters",
		Rationale:        "client capability declaration for document filter support",
	},
	"property:WorkspaceClientCapabilities.textDocumentContent": {
		ClientCapability: "workspace.textDocumentContent",
		Rationale:        "client capability declaration for workspace text document content",
	},
	"property:WorkspaceEditClientCapabilities.metadataSupport": {
		ClientCapability: "workspace.workspaceEdit.metadataSupport",
		Rationale:        "client capability declaration for WorkspaceEditMetadata",
	},
	"property:WorkspaceEditClientCapabilities.snippetEditSupport": {
		ClientCapability: "workspace.workspaceEdit.snippetEditSupport",
		Rationale:        "client capability declaration for SnippetTextEdit",
	},
	"property:WorkspaceOptions.textDocumentContent": {
		ClientCapability: "workspace.textDocumentContent",
		Rationale:        "server capability for workspace/textDocumentContent requires the client capability",
	},
	"union-arm:Diagnostic.message.MarkupContent": {
		ClientCapability: "textDocument.diagnostic.markupMessageSupport",
		Rationale:        "MarkupContent diagnostic messages are guarded by markupMessageSupport",
	},
	"union-arm:DocumentDiagnosticReportProgress.DocumentDiagnosticReport": {
		Rationale: "no 3.18 client capability advertises the expanded partial-result union; compatible output stays 3.17",
		Ungated:   true,
	},
	"union-arm:NotebookDocumentFilterNotebookType.pattern.RelativePattern": {
		ClientCapability: "textDocument.filters.relativePatternSupport",
		Rationale:        "relative patterns in document and notebook filters require relativePatternSupport",
	},
	"union-arm:NotebookDocumentFilterPattern.pattern.RelativePattern": {
		ClientCapability: "textDocument.filters.relativePatternSupport",
		Rationale:        "relative patterns in document and notebook filters require relativePatternSupport",
	},
	"union-arm:NotebookDocumentFilterScheme.pattern.RelativePattern": {
		ClientCapability: "textDocument.filters.relativePatternSupport",
		Rationale:        "relative patterns in document and notebook filters require relativePatternSupport",
	},
	"union-arm:SignatureHelp.activeParameter.null": {
		ClientCapability: "textDocument.signatureHelp.signatureInformation.noActiveParameterSupport",
		Rationale:        "null activeParameter is only valid when the client advertises noActiveParameterSupport",
	},
	"union-arm:SignatureInformation.activeParameter.null": {
		ClientCapability: "textDocument.signatureHelp.signatureInformation.noActiveParameterSupport",
		Rationale:        "null activeParameter is only valid when the client advertises noActiveParameterSupport",
	},
	"union-arm:TextDocumentEdit.edits.SnippetTextEdit": {
		ClientCapability: "workspace.workspaceEdit.snippetEditSupport",
		Rationale:        "SnippetTextEdit edits require the client snippetEditSupport capability",
	},
	"union-arm:TextDocumentFilterLanguage.pattern.RelativePattern": {
		ClientCapability: "textDocument.filters.relativePatternSupport",
		Rationale:        "relative patterns in document filters require relativePatternSupport",
	},
	"union-arm:TextDocumentFilterPattern.pattern.RelativePattern": {
		ClientCapability: "textDocument.filters.relativePatternSupport",
		Rationale:        "relative patterns in document filters require relativePatternSupport",
	},
	"union-arm:TextDocumentFilterScheme.pattern.RelativePattern": {
		ClientCapability: "textDocument.filters.relativePatternSupport",
		Rationale:        "relative patterns in document filters require relativePatternSupport",
	},
}

func validateGatingDecision(key string, entry gatingEntry) error {
	if strings.TrimSpace(entry.Rationale) == "" {
		return fmt.Errorf("gating table entry %s must record a rationale", key)
	}
	if entry.Ungated && entry.ClientCapability != "" {
		return fmt.Errorf("gating table entry %s must set either ClientCapability or Ungated, not both", key)
	}
	if !entry.Ungated && entry.ClientCapability == "" {
		return fmt.Errorf("gating table entry %s must set ClientCapability or Ungated", key)
	}
	return nil
}

// validateGatingTable verifies the reviewed table covers exactly the derived
// delta entries and that every method row agrees with its descriptor's
// clientCapability path when the metaModel supplies one.
func validateGatingTable(entries []deltaEntry, methods []*methodDef, g *generator) error {
	return validateGatingTableWith(entries, methods, g, reviewedGating)
}

func validateGatingTableWith(entries []deltaEntry, methods []*methodDef, g *generator, table map[string]gatingEntry) error {
	if len(entries) == 0 {
		return nil
	}
	byMethod := make(map[string]*methodDef, len(methods))
	for _, d := range methods {
		byMethod[d.method] = d
	}
	entryKeys := make(map[string]deltaEntry, len(entries))
	for _, e := range entries {
		entryKeys[e.Key] = e
	}
	for _, e := range entries {
		entry, ok := table[e.Key]
		if !ok {
			return fmt.Errorf("delta entry %s has no reviewed gating decision", e.Key)
		}
		if err := validateGatingDecision(e.Key, entry); err != nil {
			return err
		}
		if entry.ClientCapability != "" {
			if _, err := resolveCapabilityPath(g, entry.ClientCapability); err != nil {
				return fmt.Errorf("gating table entry %s: %w", e.Key, err)
			}
		}
		if e.Kind == deltaMethodAdded {
			def := byMethod[e.Method]
			if def == nil {
				return fmt.Errorf("method delta %s has no descriptor", e.Method)
			}
			if def.clientCapability != "" && entry.ClientCapability != def.clientCapability {
				return fmt.Errorf("method delta %s gating capability %q does not match descriptor clientCapability %q", e.Method, entry.ClientCapability, def.clientCapability)
			}
		}
	}
	for key, entry := range table {
		if err := validateGatingDecision(key, entry); err != nil {
			return err
		}
		if _, ok := entryKeys[key]; !ok {
			return fmt.Errorf("gating table entry %s is stale: no matching delta entry", key)
		}
	}
	return nil
}

// capabilityStep is one generated ClientCapabilities field traversal used by the
// profile encoder's capability lookup.
type capabilityStep struct {
	LeafType  *metamodel.Type
	FieldName string
	Next      string
	Pointer   bool
	LeafBool  bool
}

// resolveCapabilityPath validates a dotted client capability path against the
// generated ClientCapabilities structure and returns its field steps.
func resolveCapabilityPath(g *generator, path string) ([]capabilityStep, error) {
	if path == "" {
		return nil, errors.New("empty capability path")
	}
	segments := strings.Split(path, ".")
	current := "ClientCapabilities"
	steps := make([]capabilityStep, 0, len(segments))
	for i, segment := range segments {
		structDef := findStructDef(g.structDefs, exported(current))
		if structDef == nil {
			return nil, fmt.Errorf("capability path %q: structure %s not found", path, current)
		}
		structure := g.structs[current]
		if structure == nil {
			return nil, fmt.Errorf("capability path %q: structure %s not found in metaModel", path, current)
		}
		props, err := g.flatten(structure, map[string]bool{})
		if err != nil {
			return nil, fmt.Errorf("capability path %q: %w", path, err)
		}
		var prop *metamodel.Property
		for j := range props {
			if props[j].Name == segment {
				prop = &props[j]
				break
			}
		}
		if prop == nil {
			return nil, fmt.Errorf("capability path %q: segment %q is not a property of %s", path, segment, current)
		}
		var fieldDef *field
		for j := range structDef.fields {
			if structDef.fields[j].json == segment {
				fieldDef = &structDef.fields[j]
				break
			}
		}
		if fieldDef == nil {
			return nil, fmt.Errorf("capability path %q: field %q not generated for %s", path, segment, current)
		}
		pointer := fieldDef.optional && fieldDef.typ.pointer
		step := capabilityStep{FieldName: fieldDef.name, Pointer: pointer}
		if i < len(segments)-1 {
			next, ok := referenceStructName(g, &prop.Type)
			if !ok {
				return nil, fmt.Errorf("capability path %q: segment %q is not an object capability", path, segment)
			}
			step.Next = next
			steps = append(steps, step)
			current = next
			continue
		}
		step.LeafBool = fieldDef.typ.expr == "bool"
		step.LeafType = &prop.Type
		if !step.LeafBool && !pointer {
			return nil, fmt.Errorf("capability path %q: object capability leaf %q must be optional and pointer-valued", path, segment)
		}
		steps = append(steps, step)
	}
	return steps, nil
}

func referenceStructName(g *generator, t *metamodel.Type) (string, bool) {
	if t == nil {
		return "", false
	}
	if t.Kind == metamodel.KindReference {
		if _, ok := g.structs[t.Name]; ok {
			return t.Name, true
		}
		if a, ok := g.aliases[t.Name]; ok {
			return referenceStructName(g, &a.Type)
		}
	}
	return "", false
}

func findStructDef(defs []*structDef, name string) *structDef {
	for _, d := range defs {
		if d.name == name {
			return d
		}
	}
	return nil
}
