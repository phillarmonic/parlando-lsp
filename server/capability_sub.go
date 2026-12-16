package server

import (
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

func applySubCapability(capabilities *lsp318.ServerCapabilities, registration capabilityRegistration) error {
	switch registration.capability {
	case "codeActionProvider.resolveProvider":
		options, ok := capabilities.CodeActionProvider.Value.(lsp318.CodeActionOptions)
		if !ok {
			options = lsp318.CodeActionOptions{}
		}
		options.ResolveProvider = new(true)
		capabilities.CodeActionProvider = lsp318.NewServerCapabilitiesCodeActionProviderFromCodeActionOptions(options)
	case "codeLensProvider.resolveProvider":
		if capabilities.CodeLensProvider == nil {
			capabilities.CodeLensProvider = &lsp318.CodeLensOptions{}
		}
		capabilities.CodeLensProvider.ResolveProvider = new(true)
	case "completionProvider.resolveProvider":
		if capabilities.CompletionProvider == nil {
			capabilities.CompletionProvider = &lsp318.CompletionOptions{}
		}
		capabilities.CompletionProvider.ResolveProvider = new(true)
	case "diagnosticProvider.workspaceDiagnostics":
		options, ok := capabilities.DiagnosticProvider.Value.(lsp318.DiagnosticOptions)
		if !ok {
			options = lsp318.DiagnosticOptions{}
		}
		options.WorkspaceDiagnostics = true
		capabilities.DiagnosticProvider = lsp318.NewServerCapabilitiesDiagnosticProviderFromDiagnosticOptions(options)
	case "documentLinkProvider.resolveProvider":
		if capabilities.DocumentLinkProvider == nil {
			capabilities.DocumentLinkProvider = &lsp318.DocumentLinkOptions{}
		}
		capabilities.DocumentLinkProvider.ResolveProvider = new(true)
	case "documentRangeFormattingProvider.rangesSupport":
		options, ok := capabilities.DocumentRangeFormattingProvider.Value.(lsp318.DocumentRangeFormattingOptions)
		if !ok {
			options = lsp318.DocumentRangeFormattingOptions{}
		}
		options.RangesSupport = new(true)
		capabilities.DocumentRangeFormattingProvider = lsp318.NewServerCapabilitiesDocumentRangeFormattingProviderFromDocumentRangeFormattingOptions(options)
	case "inlayHintProvider.resolveProvider":
		options, ok := capabilities.InlayHintProvider.Value.(lsp318.InlayHintOptions)
		if !ok {
			options = lsp318.InlayHintOptions{}
		}
		options.ResolveProvider = new(true)
		capabilities.InlayHintProvider = lsp318.NewServerCapabilitiesInlayHintProviderFromInlayHintOptions(options)
	case "renameProvider.prepareProvider":
		options, ok := capabilities.RenameProvider.Value.(lsp318.RenameOptions)
		if !ok {
			options = lsp318.RenameOptions{}
		}
		options.PrepareProvider = new(true)
		capabilities.RenameProvider = lsp318.NewServerCapabilitiesRenameProviderFromRenameOptions(options)
	case "semanticTokensProvider.full.delta":
		options := ensureSemanticTokensOptions(capabilities)
		options.Full = lsp318.NewSemanticTokensOptionsFullFromSemanticTokensFullDelta(lsp318.SemanticTokensFullDelta{
			Delta: new(true),
		})
		capabilities.SemanticTokensProvider = lsp318.NewServerCapabilitiesSemanticTokensProviderFromSemanticTokensOptions(options)
	case "semanticTokensProvider.range":
		options := ensureSemanticTokensOptions(capabilities)
		options.Range = lsp318.NewSemanticTokensOptionsRangeFromBool(true)
		capabilities.SemanticTokensProvider = lsp318.NewServerCapabilitiesSemanticTokensProviderFromSemanticTokensOptions(options)
	case "workspaceSymbolProvider.resolveProvider":
		options, ok := capabilities.WorkspaceSymbolProvider.Value.(lsp318.WorkspaceSymbolOptions)
		if !ok {
			options = lsp318.WorkspaceSymbolOptions{}
		}
		options.ResolveProvider = new(true)
		capabilities.WorkspaceSymbolProvider = lsp318.NewServerCapabilitiesWorkspaceSymbolProviderFromWorkspaceSymbolOptions(options)
	case "workspace.textDocumentContent":
		applyTextDocumentContentCapability(capabilities, registration)
	case "workspace.workspaceFolders":
		applyWorkspaceFoldersCapability(capabilities, registration)
	case "workspace.workspaceFolders.changeNotifications":
		applyWorkspaceFoldersChangeNotifications(capabilities, registration)
	case "workspace.fileOperations.didCreate", "workspace.fileOperations.didDelete",
		"workspace.fileOperations.didRename", "workspace.fileOperations.willCreate",
		"workspace.fileOperations.willDelete", "workspace.fileOperations.willRename":
		if err := applyFileOperationCapability(capabilities, registration); err != nil {
			return err
		}
	case "textDocumentSync", "textDocumentSync.openClose", "textDocumentSync.save",
		"textDocumentSync.willSave", "textDocumentSync.willSaveWaitUntil":
		applyTextDocumentSyncCapability(capabilities, registration.capability)
	default:
		return capabilityOptionTypeError(registration, "a supported capability")
	}
	return nil
}

func ensureSemanticTokensOptions(capabilities *lsp318.ServerCapabilities) lsp318.SemanticTokensOptions {
	if existing, ok := capabilities.SemanticTokensProvider.Value.(lsp318.SemanticTokensOptions); ok {
		return existing
	}
	return lsp318.SemanticTokensOptions{
		Legend: lsp318.SemanticTokensLegend{
			TokenTypes:     []string{},
			TokenModifiers: []string{},
		},
	}
}

func ensureWorkspace(capabilities *lsp318.ServerCapabilities) *lsp318.WorkspaceOptions {
	if capabilities.Workspace == nil {
		capabilities.Workspace = &lsp318.WorkspaceOptions{}
	}
	return capabilities.Workspace
}

func applyTextDocumentContentCapability(capabilities *lsp318.ServerCapabilities, registration capabilityRegistration) {
	workspace := ensureWorkspace(capabilities)
	if registration.options == nil {
		if workspace.TextDocumentContent.IsZero() {
			workspace.TextDocumentContent = lsp318.NewWorkspaceOptionsTextDocumentContentFromTextDocumentContentOptions(
				lsp318.TextDocumentContentOptions{Schemes: []string{}})
		}
		return
	}
	options, ok := registration.options.(lsp318.TextDocumentContentOptions)
	if !ok {
		return
	}
	workspace.TextDocumentContent = lsp318.NewWorkspaceOptionsTextDocumentContentFromTextDocumentContentOptions(options)
}

func applyWorkspaceFoldersCapability(capabilities *lsp318.ServerCapabilities, registration capabilityRegistration) {
	workspace := ensureWorkspace(capabilities)
	if registration.options == nil {
		if workspace.WorkspaceFolders == nil {
			workspace.WorkspaceFolders = &lsp318.WorkspaceFoldersServerCapabilities{Supported: new(true)}
		}
		return
	}
	options, ok := registration.options.(lsp318.WorkspaceFoldersServerCapabilities)
	if !ok {
		return
	}
	if options.Supported == nil {
		options.Supported = new(true)
	}
	value := options
	workspace.WorkspaceFolders = &value
}

func applyWorkspaceFoldersChangeNotifications(capabilities *lsp318.ServerCapabilities, registration capabilityRegistration) {
	workspace := ensureWorkspace(capabilities)
	if workspace.WorkspaceFolders == nil {
		workspace.WorkspaceFolders = &lsp318.WorkspaceFoldersServerCapabilities{Supported: new(true)}
	}
	if workspace.WorkspaceFolders.Supported == nil {
		workspace.WorkspaceFolders.Supported = new(true)
	}
	if registration.options == nil {
		workspace.WorkspaceFolders.ChangeNotifications = lsp318.NewWorkspaceFoldersServerCapabilitiesChangeNotificationsFromBool(true)
		return
	}
	if options, ok := registration.options.(lsp318.WorkspaceFoldersServerCapabilitiesChangeNotifications); ok {
		workspace.WorkspaceFolders.ChangeNotifications = options
	}
}

func applyFileOperationCapability(capabilities *lsp318.ServerCapabilities, registration capabilityRegistration) error {
	workspace := ensureWorkspace(capabilities)
	if workspace.FileOperations == nil {
		workspace.FileOperations = &lsp318.FileOperationOptions{}
	}
	var target **lsp318.FileOperationRegistrationOptions
	switch registration.capability {
	case "workspace.fileOperations.didCreate":
		target = &workspace.FileOperations.DidCreate
	case "workspace.fileOperations.didDelete":
		target = &workspace.FileOperations.DidDelete
	case "workspace.fileOperations.didRename":
		target = &workspace.FileOperations.DidRename
	case "workspace.fileOperations.willCreate":
		target = &workspace.FileOperations.WillCreate
	case "workspace.fileOperations.willDelete":
		target = &workspace.FileOperations.WillDelete
	case "workspace.fileOperations.willRename":
		target = &workspace.FileOperations.WillRename
	}
	if registration.options == nil {
		if *target == nil {
			*target = emptyFileOperation()
		}
		return nil
	}
	options, ok := registration.options.(lsp318.FileOperationRegistrationOptions)
	if !ok {
		return capabilityOptionTypeError(registration, "FileOperationRegistrationOptions")
	}
	value := options
	*target = &value
	return nil
}

func applyTextDocumentSyncCapability(capabilities *lsp318.ServerCapabilities, capability string) {
	options, ok := capabilities.TextDocumentSync.Value.(lsp318.TextDocumentSyncOptions)
	if !ok {
		options = lsp318.TextDocumentSyncOptions{}
	}
	switch capability {
	case "textDocumentSync":
		change := lsp318.TextDocumentSyncKindIncremental
		options.Change = &change
	case "textDocumentSync.openClose":
		options.OpenClose = new(true)
	case "textDocumentSync.save":
		options.Save = lsp318.NewTextDocumentSyncOptionsSaveFromBool(true)
	case "textDocumentSync.willSave":
		options.WillSave = new(true)
	case "textDocumentSync.willSaveWaitUntil":
		options.WillSaveWaitUntil = new(true)
	}
	capabilities.TextDocumentSync = lsp318.NewServerCapabilitiesTextDocumentSyncFromTextDocumentSyncOptions(options)
}
