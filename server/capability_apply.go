package server

import (
	"fmt"
	"slices"

	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

func applyCapability(capabilities *lsp318.ServerCapabilities, registration capabilityRegistration, commands []string) error {
	switch registration.capability {
	case "callHierarchyProvider":
		if registration.options == nil {
			if capabilities.CallHierarchyProvider.IsZero() {
				capabilities.CallHierarchyProvider = lsp318.NewServerCapabilitiesCallHierarchyProviderFromBool(true)
			}
			return nil
		}
		options, ok := registration.options.(lsp318.CallHierarchyOptions)
		if !ok {
			return capabilityOptionTypeError(registration, "CallHierarchyOptions")
		}
		capabilities.CallHierarchyProvider = lsp318.NewServerCapabilitiesCallHierarchyProviderFromCallHierarchyOptions(options)
	case "codeActionProvider":
		if registration.options == nil {
			if capabilities.CodeActionProvider.IsZero() {
				capabilities.CodeActionProvider = lsp318.NewServerCapabilitiesCodeActionProviderFromBool(true)
			}
			return nil
		}
		options, ok := registration.options.(lsp318.CodeActionOptions)
		if !ok {
			return capabilityOptionTypeError(registration, "CodeActionOptions")
		}
		capabilities.CodeActionProvider = lsp318.NewServerCapabilitiesCodeActionProviderFromCodeActionOptions(options)
	case "codeLensProvider":
		if err := applyPointerProvider(&capabilities.CodeLensProvider, registration, lsp318.CodeLensOptions{}); err != nil {
			return err
		}
	case "colorProvider":
		if registration.options == nil {
			if capabilities.ColorProvider.IsZero() {
				capabilities.ColorProvider = lsp318.NewServerCapabilitiesColorProviderFromBool(true)
			}
			return nil
		}
		options, ok := registration.options.(lsp318.DocumentColorOptions)
		if !ok {
			return capabilityOptionTypeError(registration, "DocumentColorOptions")
		}
		capabilities.ColorProvider = lsp318.NewServerCapabilitiesColorProviderFromDocumentColorOptions(options)
	case "completionProvider":
		if err := applyPointerProvider(&capabilities.CompletionProvider, registration, lsp318.CompletionOptions{}); err != nil {
			return err
		}
	case "declarationProvider":
		return applyUnionBool(&capabilities.DeclarationProvider, registration,
			lsp318.NewServerCapabilitiesDeclarationProviderFromBool,
			func(options any) (lsp318.ServerCapabilitiesDeclarationProvider, error) {
				value, ok := options.(lsp318.DeclarationOptions)
				if !ok {
					return lsp318.ServerCapabilitiesDeclarationProvider{}, capabilityOptionTypeError(registration, "DeclarationOptions")
				}
				return lsp318.NewServerCapabilitiesDeclarationProviderFromDeclarationOptions(value), nil
			})
	case "definitionProvider":
		return applyUnionBool(&capabilities.DefinitionProvider, registration,
			lsp318.NewServerCapabilitiesDefinitionProviderFromBool,
			func(options any) (lsp318.ServerCapabilitiesDefinitionProvider, error) {
				value, ok := options.(lsp318.DefinitionOptions)
				if !ok {
					return lsp318.ServerCapabilitiesDefinitionProvider{}, capabilityOptionTypeError(registration, "DefinitionOptions")
				}
				return lsp318.NewServerCapabilitiesDefinitionProviderFromDefinitionOptions(value), nil
			})
	case "diagnosticProvider":
		if registration.options == nil {
			if capabilities.DiagnosticProvider.IsZero() {
				capabilities.DiagnosticProvider = lsp318.NewServerCapabilitiesDiagnosticProviderFromDiagnosticOptions(lsp318.DiagnosticOptions{})
			}
			return nil
		}
		options, ok := registration.options.(lsp318.DiagnosticOptions)
		if !ok {
			return capabilityOptionTypeError(registration, "DiagnosticOptions")
		}
		capabilities.DiagnosticProvider = lsp318.NewServerCapabilitiesDiagnosticProviderFromDiagnosticOptions(options)
	case "documentFormattingProvider":
		if registration.options == nil {
			if capabilities.DocumentFormattingProvider.IsZero() {
				capabilities.DocumentFormattingProvider = lsp318.NewServerCapabilitiesDocumentFormattingProviderFromBool(true)
			}
			return nil
		}
		options, ok := registration.options.(lsp318.DocumentFormattingOptions)
		if !ok {
			return capabilityOptionTypeError(registration, "DocumentFormattingOptions")
		}
		capabilities.DocumentFormattingProvider = lsp318.NewServerCapabilitiesDocumentFormattingProviderFromDocumentFormattingOptions(options)
	case "documentHighlightProvider":
		if registration.options == nil {
			if capabilities.DocumentHighlightProvider.IsZero() {
				capabilities.DocumentHighlightProvider = lsp318.NewServerCapabilitiesDocumentHighlightProviderFromBool(true)
			}
			return nil
		}
		options, ok := registration.options.(lsp318.DocumentHighlightOptions)
		if !ok {
			return capabilityOptionTypeError(registration, "DocumentHighlightOptions")
		}
		capabilities.DocumentHighlightProvider = lsp318.NewServerCapabilitiesDocumentHighlightProviderFromDocumentHighlightOptions(options)
	case "documentLinkProvider":
		if err := applyPointerProvider(&capabilities.DocumentLinkProvider, registration, lsp318.DocumentLinkOptions{}); err != nil {
			return err
		}
	case "documentOnTypeFormattingProvider":
		if err := applyPointerProvider(&capabilities.DocumentOnTypeFormattingProvider, registration, lsp318.DocumentOnTypeFormattingOptions{}); err != nil {
			return err
		}
	case "documentRangeFormattingProvider":
		if registration.options == nil {
			if capabilities.DocumentRangeFormattingProvider.IsZero() {
				capabilities.DocumentRangeFormattingProvider = lsp318.NewServerCapabilitiesDocumentRangeFormattingProviderFromBool(true)
			}
			return nil
		}
		options, ok := registration.options.(lsp318.DocumentRangeFormattingOptions)
		if !ok {
			return capabilityOptionTypeError(registration, "DocumentRangeFormattingOptions")
		}
		capabilities.DocumentRangeFormattingProvider = lsp318.NewServerCapabilitiesDocumentRangeFormattingProviderFromDocumentRangeFormattingOptions(options)
	case "documentSymbolProvider":
		if registration.options == nil {
			if capabilities.DocumentSymbolProvider.IsZero() {
				capabilities.DocumentSymbolProvider = lsp318.NewServerCapabilitiesDocumentSymbolProviderFromBool(true)
			}
			return nil
		}
		options, ok := registration.options.(lsp318.DocumentSymbolOptions)
		if !ok {
			return capabilityOptionTypeError(registration, "DocumentSymbolOptions")
		}
		capabilities.DocumentSymbolProvider = lsp318.NewServerCapabilitiesDocumentSymbolProviderFromDocumentSymbolOptions(options)
	case "executeCommandProvider":
		return applyExecuteCommandProvider(capabilities, registration, commands)
	case "foldingRangeProvider":
		if registration.options == nil {
			if capabilities.FoldingRangeProvider.IsZero() {
				capabilities.FoldingRangeProvider = lsp318.NewServerCapabilitiesFoldingRangeProviderFromBool(true)
			}
			return nil
		}
		options, ok := registration.options.(lsp318.FoldingRangeOptions)
		if !ok {
			return capabilityOptionTypeError(registration, "FoldingRangeOptions")
		}
		capabilities.FoldingRangeProvider = lsp318.NewServerCapabilitiesFoldingRangeProviderFromFoldingRangeOptions(options)
	case "hoverProvider":
		return applyUnionBool(&capabilities.HoverProvider, registration,
			lsp318.NewServerCapabilitiesHoverProviderFromBool,
			func(options any) (lsp318.ServerCapabilitiesHoverProvider, error) {
				value, ok := options.(lsp318.HoverOptions)
				if !ok {
					return lsp318.ServerCapabilitiesHoverProvider{}, capabilityOptionTypeError(registration, "HoverOptions")
				}
				return lsp318.NewServerCapabilitiesHoverProviderFromHoverOptions(value), nil
			})
	case "implementationProvider":
		if registration.options == nil {
			if capabilities.ImplementationProvider.IsZero() {
				capabilities.ImplementationProvider = lsp318.NewServerCapabilitiesImplementationProviderFromBool(true)
			}
			return nil
		}
		options, ok := registration.options.(lsp318.ImplementationOptions)
		if !ok {
			return capabilityOptionTypeError(registration, "ImplementationOptions")
		}
		capabilities.ImplementationProvider = lsp318.NewServerCapabilitiesImplementationProviderFromImplementationOptions(options)
	case "inlayHintProvider":
		return applyUnionBool(&capabilities.InlayHintProvider, registration,
			lsp318.NewServerCapabilitiesInlayHintProviderFromBool,
			func(options any) (lsp318.ServerCapabilitiesInlayHintProvider, error) {
				value, ok := options.(lsp318.InlayHintOptions)
				if !ok {
					return lsp318.ServerCapabilitiesInlayHintProvider{}, capabilityOptionTypeError(registration, "InlayHintOptions")
				}
				return lsp318.NewServerCapabilitiesInlayHintProviderFromInlayHintOptions(value), nil
			})
	case "inlineCompletionProvider":
		return applyUnionBool(&capabilities.InlineCompletionProvider, registration,
			lsp318.NewServerCapabilitiesInlineCompletionProviderFromBool,
			func(options any) (lsp318.ServerCapabilitiesInlineCompletionProvider, error) {
				value, ok := options.(lsp318.InlineCompletionOptions)
				if !ok {
					return lsp318.ServerCapabilitiesInlineCompletionProvider{}, capabilityOptionTypeError(registration, "InlineCompletionOptions")
				}
				return lsp318.NewServerCapabilitiesInlineCompletionProviderFromInlineCompletionOptions(value), nil
			})
	case "inlineValueProvider":
		if registration.options == nil {
			if capabilities.InlineValueProvider.IsZero() {
				capabilities.InlineValueProvider = lsp318.NewServerCapabilitiesInlineValueProviderFromBool(true)
			}
			return nil
		}
		options, ok := registration.options.(lsp318.InlineValueOptions)
		if !ok {
			return capabilityOptionTypeError(registration, "InlineValueOptions")
		}
		capabilities.InlineValueProvider = lsp318.NewServerCapabilitiesInlineValueProviderFromInlineValueOptions(options)
	case "linkedEditingRangeProvider":
		if registration.options == nil {
			if capabilities.LinkedEditingRangeProvider.IsZero() {
				capabilities.LinkedEditingRangeProvider = lsp318.NewServerCapabilitiesLinkedEditingRangeProviderFromBool(true)
			}
			return nil
		}
		options, ok := registration.options.(lsp318.LinkedEditingRangeOptions)
		if !ok {
			return capabilityOptionTypeError(registration, "LinkedEditingRangeOptions")
		}
		capabilities.LinkedEditingRangeProvider = lsp318.NewServerCapabilitiesLinkedEditingRangeProviderFromLinkedEditingRangeOptions(options)
	case "monikerProvider":
		if registration.options == nil {
			if capabilities.MonikerProvider.IsZero() {
				capabilities.MonikerProvider = lsp318.NewServerCapabilitiesMonikerProviderFromBool(true)
			}
			return nil
		}
		options, ok := registration.options.(lsp318.MonikerOptions)
		if !ok {
			return capabilityOptionTypeError(registration, "MonikerOptions")
		}
		capabilities.MonikerProvider = lsp318.NewServerCapabilitiesMonikerProviderFromMonikerOptions(options)
	case "notebookDocumentSync":
		if registration.options == nil {
			if capabilities.NotebookDocumentSync.IsZero() {
				capabilities.NotebookDocumentSync = lsp318.NewServerCapabilitiesNotebookDocumentSyncFromNotebookDocumentSyncOptions(
					lsp318.NotebookDocumentSyncOptions{NotebookSelector: []lsp318.NotebookDocumentSyncOptionsNotebookSelector{}})
			}
			return nil
		}
		options, ok := registration.options.(lsp318.NotebookDocumentSyncOptions)
		if !ok {
			return capabilityOptionTypeError(registration, "NotebookDocumentSyncOptions")
		}
		capabilities.NotebookDocumentSync = lsp318.NewServerCapabilitiesNotebookDocumentSyncFromNotebookDocumentSyncOptions(options)
	case "referencesProvider":
		if registration.options == nil {
			if capabilities.ReferencesProvider.IsZero() {
				capabilities.ReferencesProvider = lsp318.NewServerCapabilitiesReferencesProviderFromBool(true)
			}
			return nil
		}
		options, ok := registration.options.(lsp318.ReferenceOptions)
		if !ok {
			return capabilityOptionTypeError(registration, "ReferenceOptions")
		}
		capabilities.ReferencesProvider = lsp318.NewServerCapabilitiesReferencesProviderFromReferenceOptions(options)
	case "renameProvider":
		return applyUnionBool(&capabilities.RenameProvider, registration,
			lsp318.NewServerCapabilitiesRenameProviderFromBool,
			func(options any) (lsp318.ServerCapabilitiesRenameProvider, error) {
				value, ok := options.(lsp318.RenameOptions)
				if !ok {
					return lsp318.ServerCapabilitiesRenameProvider{}, capabilityOptionTypeError(registration, "RenameOptions")
				}
				return lsp318.NewServerCapabilitiesRenameProviderFromRenameOptions(value), nil
			})
	case "selectionRangeProvider":
		if registration.options == nil {
			if capabilities.SelectionRangeProvider.IsZero() {
				capabilities.SelectionRangeProvider = lsp318.NewServerCapabilitiesSelectionRangeProviderFromBool(true)
			}
			return nil
		}
		options, ok := registration.options.(lsp318.SelectionRangeOptions)
		if !ok {
			return capabilityOptionTypeError(registration, "SelectionRangeOptions")
		}
		capabilities.SelectionRangeProvider = lsp318.NewServerCapabilitiesSelectionRangeProviderFromSelectionRangeOptions(options)
	case "semanticTokensProvider":
		return applySemanticTokensProvider(capabilities, registration)
	case "signatureHelpProvider":
		if err := applyPointerProvider(&capabilities.SignatureHelpProvider, registration, lsp318.SignatureHelpOptions{}); err != nil {
			return err
		}
	case "typeDefinitionProvider":
		if registration.options == nil {
			if capabilities.TypeDefinitionProvider.IsZero() {
				capabilities.TypeDefinitionProvider = lsp318.NewServerCapabilitiesTypeDefinitionProviderFromBool(true)
			}
			return nil
		}
		options, ok := registration.options.(lsp318.TypeDefinitionOptions)
		if !ok {
			return capabilityOptionTypeError(registration, "TypeDefinitionOptions")
		}
		capabilities.TypeDefinitionProvider = lsp318.NewServerCapabilitiesTypeDefinitionProviderFromTypeDefinitionOptions(options)
	case "typeHierarchyProvider":
		if registration.options == nil {
			if capabilities.TypeHierarchyProvider.IsZero() {
				capabilities.TypeHierarchyProvider = lsp318.NewServerCapabilitiesTypeHierarchyProviderFromBool(true)
			}
			return nil
		}
		options, ok := registration.options.(lsp318.TypeHierarchyOptions)
		if !ok {
			return capabilityOptionTypeError(registration, "TypeHierarchyOptions")
		}
		capabilities.TypeHierarchyProvider = lsp318.NewServerCapabilitiesTypeHierarchyProviderFromTypeHierarchyOptions(options)
	case "workspaceSymbolProvider":
		return applyUnionBool(&capabilities.WorkspaceSymbolProvider, registration,
			lsp318.NewServerCapabilitiesWorkspaceSymbolProviderFromBool,
			func(options any) (lsp318.ServerCapabilitiesWorkspaceSymbolProvider, error) {
				value, ok := options.(lsp318.WorkspaceSymbolOptions)
				if !ok {
					return lsp318.ServerCapabilitiesWorkspaceSymbolProvider{}, capabilityOptionTypeError(registration, "WorkspaceSymbolOptions")
				}
				return lsp318.NewServerCapabilitiesWorkspaceSymbolProviderFromWorkspaceSymbolOptions(value), nil
			})
	default:
		return applySubCapability(capabilities, registration)
	}
	return nil
}

func applyUnionBool[T any](target *T, registration capabilityRegistration, fromBool func(bool) T, refine func(any) (T, error)) error {
	if registration.options == nil {
		var zero T
		_ = zero
		if isZeroUnion(target) {
			*target = fromBool(true)
		}
		return nil
	}
	refined, err := refine(registration.options)
	if err != nil {
		return err
	}
	*target = refined
	return nil
}

func isZeroUnion[T any](target *T) bool {
	type zeroReporter interface{ IsZero() bool }
	if value, ok := any(*target).(zeroReporter); ok {
		return value.IsZero()
	}
	return false
}

func applyPointerProvider[T any](target **T, registration capabilityRegistration, minimal T) error {
	if registration.options == nil {
		if *target == nil {
			value := minimal
			*target = &value
		}
		return nil
	}
	options, ok := registration.options.(T)
	if !ok {
		return capabilityOptionTypeError(registration, fmt.Sprintf("%T", minimal))
	}
	value := options
	*target = &value
	return nil
}

func applySemanticTokensProvider(capabilities *lsp318.ServerCapabilities, registration capabilityRegistration) error {
	if registration.options == nil {
		if capabilities.SemanticTokensProvider.IsZero() {
			minimal := lsp318.SemanticTokensOptions{
				Legend: lsp318.SemanticTokensLegend{
					TokenTypes:     []string{},
					TokenModifiers: []string{},
				},
			}
			if registration.method == lsp318.TextDocumentSemanticTokensFull.Method() {
				minimal.Full = lsp318.NewSemanticTokensOptionsFullFromBool(true)
			}
			capabilities.SemanticTokensProvider = lsp318.NewServerCapabilitiesSemanticTokensProviderFromSemanticTokensOptions(minimal)
		}
		return nil
	}
	options, ok := registration.options.(lsp318.SemanticTokensOptions)
	if !ok {
		return capabilityOptionTypeError(registration, "SemanticTokensOptions")
	}
	capabilities.SemanticTokensProvider = lsp318.NewServerCapabilitiesSemanticTokensProviderFromSemanticTokensOptions(options)
	return nil
}

func applyExecuteCommandProvider(capabilities *lsp318.ServerCapabilities, registration capabilityRegistration, commands []string) error {
	combined := append([]string(nil), commands...)
	if registration.options != nil {
		options, ok := registration.options.(lsp318.ExecuteCommandOptions)
		if !ok {
			return capabilityOptionTypeError(registration, "ExecuteCommandOptions")
		}
		for _, command := range options.Commands {
			if !containsString(combined, command) {
				combined = append(combined, command)
			}
		}
		capabilities.ExecuteCommandProvider = &lsp318.ExecuteCommandOptions{
			WorkDoneProgress: options.WorkDoneProgress,
			Commands:         combined,
		}
		return nil
	}
	if combined == nil {
		combined = []string{}
	}
	capabilities.ExecuteCommandProvider = &lsp318.ExecuteCommandOptions{Commands: combined}
	return nil
}

func containsString(values []string, wanted string) bool {
	return slices.Contains(values, wanted)
}

func capabilityOptionTypeError(registration capabilityRegistration, expected string) error {
	return fmt.Errorf("%w: %s options must be %s", ErrInvalidCapability, registration.capability, expected)
}
