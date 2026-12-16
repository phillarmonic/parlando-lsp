package server

import (
	json "encoding/json/v2"
	"fmt"
	"slices"
	"strings"

	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/protocol/lsp318"
)

type capabilityRegistration struct {
	options    any
	method     string
	capability string
}

func (s *Server) buildServerCapabilities(encoding lsp318.PositionEncodingKind) (lsp318.ServerCapabilities, error) {
	registrations, commands := s.capabilityRegistrations()
	capabilities := lsp318.ServerCapabilities{}
	for _, registration := range registrations {
		if err := applyCapability(&capabilities, registration, commands); err != nil {
			return lsp318.ServerCapabilities{}, err
		}
	}
	positionEncoding := encoding
	capabilities.PositionEncoding = &positionEncoding
	return capabilities, nil
}

func (s *Server) capabilityRegistrations() ([]capabilityRegistration, []string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	registrations := make([]capabilityRegistration, 0, len(s.requests)+len(s.notifications))
	appendEntry := func(method string, entry *methodEntry) {
		if entry == nil || entry.capability == "" {
			return
		}
		registrations = append(registrations, capabilityRegistration{
			method:     method,
			capability: entry.capability,
			options:    entry.options,
		})
	}
	for method, entry := range s.requests {
		appendEntry(method, entry)
	}
	for method, entry := range s.notifications {
		appendEntry(method, entry)
	}
	slices.SortFunc(registrations, func(left, right capabilityRegistration) int {
		if order := strings.Compare(left.capability, right.capability); order != 0 {
			return order
		}
		return strings.Compare(left.method, right.method)
	})
	commands := make([]string, 0, len(s.commands))
	for command := range s.commands {
		commands = append(commands, command)
	}
	slices.Sort(commands)
	return registrations, commands
}

func normalizeCapabilityOptions(capability string, option any) (any, error) {
	if option == nil {
		return nil, nil //nolint:nilnil // A nil options value requests the minimal capability form.
	}
	switch capability {
	case "callHierarchyProvider":
		return typedCapabilityOption[lsp318.CallHierarchyOptions](capability, option)
	case "codeActionProvider":
		return typedCapabilityOption[lsp318.CodeActionOptions](capability, option)
	case "codeLensProvider":
		return typedCapabilityOption[lsp318.CodeLensOptions](capability, option)
	case "colorProvider":
		return typedCapabilityOption[lsp318.DocumentColorOptions](capability, option)
	case "completionProvider":
		return typedCapabilityOption[lsp318.CompletionOptions](capability, option)
	case "declarationProvider":
		return typedCapabilityOption[lsp318.DeclarationOptions](capability, option)
	case "definitionProvider":
		return typedCapabilityOption[lsp318.DefinitionOptions](capability, option)
	case "diagnosticProvider":
		return typedCapabilityOption[lsp318.DiagnosticOptions](capability, option)
	case "documentFormattingProvider":
		return typedCapabilityOption[lsp318.DocumentFormattingOptions](capability, option)
	case "documentHighlightProvider":
		return typedCapabilityOption[lsp318.DocumentHighlightOptions](capability, option)
	case "documentLinkProvider":
		return typedCapabilityOption[lsp318.DocumentLinkOptions](capability, option)
	case "documentOnTypeFormattingProvider":
		return typedCapabilityOption[lsp318.DocumentOnTypeFormattingOptions](capability, option)
	case "documentRangeFormattingProvider":
		return typedCapabilityOption[lsp318.DocumentRangeFormattingOptions](capability, option)
	case "documentSymbolProvider":
		return typedCapabilityOption[lsp318.DocumentSymbolOptions](capability, option)
	case "executeCommandProvider":
		value, err := typedCapabilityOption[lsp318.ExecuteCommandOptions](capability, option)
		if err != nil {
			return nil, err
		}
		if value.Commands == nil {
			return nil, fmt.Errorf("%w: %s commands must be an array", ErrInvalidCapability, capability)
		}
		return value, nil
	case "foldingRangeProvider":
		return typedCapabilityOption[lsp318.FoldingRangeOptions](capability, option)
	case "hoverProvider":
		return unionCapabilityOption[lsp318.HoverOptions](capability, option)
	case "implementationProvider":
		return typedCapabilityOption[lsp318.ImplementationOptions](capability, option)
	case "inlayHintProvider":
		return unionCapabilityOption[lsp318.InlayHintOptions](capability, option)
	case "inlineCompletionProvider":
		return unionCapabilityOption[lsp318.InlineCompletionOptions](capability, option)
	case "inlineValueProvider":
		return typedCapabilityOption[lsp318.InlineValueOptions](capability, option)
	case "linkedEditingRangeProvider":
		return typedCapabilityOption[lsp318.LinkedEditingRangeOptions](capability, option)
	case "monikerProvider":
		return typedCapabilityOption[lsp318.MonikerOptions](capability, option)
	case "notebookDocumentSync":
		value, err := typedCapabilityOption[lsp318.NotebookDocumentSyncOptions](capability, option)
		if err != nil {
			return nil, err
		}
		if value.NotebookSelector == nil {
			return nil, fmt.Errorf("%w: %s notebookSelector must be an array", ErrInvalidCapability, capability)
		}
		return value, nil
	case "referencesProvider":
		return typedCapabilityOption[lsp318.ReferenceOptions](capability, option)
	case "renameProvider":
		return unionCapabilityOption[lsp318.RenameOptions](capability, option)
	case "selectionRangeProvider":
		return typedCapabilityOption[lsp318.SelectionRangeOptions](capability, option)
	case "semanticTokensProvider":
		value, err := typedCapabilityOption[lsp318.SemanticTokensOptions](capability, option)
		if err != nil {
			return nil, err
		}
		if value.Legend.TokenTypes == nil || value.Legend.TokenModifiers == nil {
			return nil, fmt.Errorf("%w: %s legend tokenTypes and tokenModifiers must be arrays", ErrInvalidCapability, capability)
		}
		return value, nil
	case "signatureHelpProvider":
		return typedCapabilityOption[lsp318.SignatureHelpOptions](capability, option)
	case "typeDefinitionProvider":
		return typedCapabilityOption[lsp318.TypeDefinitionOptions](capability, option)
	case "typeHierarchyProvider":
		return typedCapabilityOption[lsp318.TypeHierarchyOptions](capability, option)
	case "workspaceSymbolProvider":
		return typedCapabilityOption[lsp318.WorkspaceSymbolOptions](capability, option)
	case "workspace.textDocumentContent":
		value, err := typedCapabilityOption[lsp318.TextDocumentContentOptions](capability, option)
		if err != nil {
			return nil, err
		}
		if value.Schemes == nil {
			return nil, fmt.Errorf("%w: %s schemes must be an array", ErrInvalidCapability, capability)
		}
		return value, nil
	case "workspace.workspaceFolders":
		return typedCapabilityOption[lsp318.WorkspaceFoldersServerCapabilities](capability, option)
	case "workspace.workspaceFolders.changeNotifications":
		return changeNotificationsOption(capability, option)
	case "workspace.fileOperations.didCreate", "workspace.fileOperations.didDelete",
		"workspace.fileOperations.didRename", "workspace.fileOperations.willCreate",
		"workspace.fileOperations.willDelete", "workspace.fileOperations.willRename":
		return fileOperationOption(capability, option)
	case "codeActionProvider.resolveProvider", "codeLensProvider.resolveProvider",
		"completionProvider.resolveProvider", "diagnosticProvider.workspaceDiagnostics",
		"documentLinkProvider.resolveProvider", "documentRangeFormattingProvider.rangesSupport",
		"inlayHintProvider.resolveProvider", "renameProvider.prepareProvider",
		"semanticTokensProvider.full.delta", "semanticTokensProvider.range",
		"workspaceSymbolProvider.resolveProvider",
		"textDocumentSync", "textDocumentSync.openClose", "textDocumentSync.save",
		"textDocumentSync.willSave", "textDocumentSync.willSaveWaitUntil":
		return nil, fmt.Errorf("%w: %s does not accept options", ErrInvalidCapability, capability)
	default:
		return nil, fmt.Errorf("%w: unknown capability path %q", ErrInvalidCapability, capability)
	}
}

func typedCapabilityOption[T any](capability string, option any) (T, error) {
	var value T
	switch typed := option.(type) {
	case *T:
		if typed == nil {
			return value, fmt.Errorf("%w: %s options must not be nil", ErrInvalidCapability, capability)
		}
		value = *typed
	case T:
		value = typed
	default:
		return value, fmt.Errorf("%w: %s expects %T, got %T", ErrInvalidCapability, capability, value, option)
	}
	encoded, err := json.Marshal(value, json.Deterministic(true))
	if err != nil {
		return value, fmt.Errorf("%w: %s: %w", ErrInvalidCapability, capability, err)
	}
	var decoded T
	if err := json.Unmarshal(encoded, &decoded, json.RejectUnknownMembers(true)); err != nil {
		return value, fmt.Errorf("%w: %s: %w", ErrInvalidCapability, capability, err)
	}
	return value, nil
}

func unionCapabilityOption[T any](capability string, option any) (any, error) {
	if flag, ok := option.(bool); ok {
		if !flag {
			return nil, fmt.Errorf("%w: %s cannot be false while its handler is registered", ErrInvalidCapability, capability)
		}
		return nil, nil //nolint:nilnil // true requests the minimal capability form.
	}
	value, err := typedCapabilityOption[T](capability, option)
	if err != nil {
		return nil, err
	}
	return value, nil
}

func changeNotificationsOption(capability string, option any) (any, error) {
	switch typed := option.(type) {
	case lsp318.WorkspaceFoldersServerCapabilitiesChangeNotifications:
		return typed, nil
	case *lsp318.WorkspaceFoldersServerCapabilitiesChangeNotifications:
		if typed == nil {
			return nil, fmt.Errorf("%w: %s options must not be nil", ErrInvalidCapability, capability)
		}
		return *typed, nil
	case bool:
		if !typed {
			return nil, fmt.Errorf("%w: %s cannot be false while its handler is registered", ErrInvalidCapability, capability)
		}
		return lsp318.NewWorkspaceFoldersServerCapabilitiesChangeNotificationsFromBool(true), nil
	case string:
		return lsp318.NewWorkspaceFoldersServerCapabilitiesChangeNotificationsFromString(typed), nil
	default:
		return nil, fmt.Errorf("%w: %s expects %T, bool or string, got %T", ErrInvalidCapability, capability, lsp318.WorkspaceFoldersServerCapabilitiesChangeNotifications{}, option)
	}
}

func fileOperationOption(capability string, option any) (any, error) {
	value, err := typedCapabilityOption[lsp318.FileOperationRegistrationOptions](capability, option)
	if err != nil {
		return nil, err
	}
	if value.Filters == nil {
		return nil, fmt.Errorf("%w: %s filters must be an array", ErrInvalidCapability, capability)
	}
	return value, nil
}

func filterCapabilities(capabilities lsp318.ServerCapabilities, profile protocol.Profile, clientCaps *lsp318.ClientCapabilities) lsp318.ServerCapabilities {
	if capabilities.Workspace == nil {
		return capabilities
	}
	allowsContent := profile == protocol.Profile318 ||
		(profile == protocol.ProfileCompatible && clientCaps != nil &&
			clientCaps.Workspace != nil && clientCaps.Workspace.TextDocumentContent != nil)
	if !allowsContent {
		capabilities.Workspace.TextDocumentContent = lsp318.WorkspaceOptionsTextDocumentContent{}
	}
	if capabilities.Workspace.WorkspaceFolders == nil &&
		capabilities.Workspace.FileOperations == nil &&
		capabilities.Workspace.TextDocumentContent.IsZero() {
		capabilities.Workspace = nil
	}
	return capabilities
}

func validateCapabilities(capabilities lsp318.ServerCapabilities, profile protocol.Profile, clientCaps *lsp318.ClientCapabilities) error {
	marshalers := lsp318.ProfileMarshalers(profile, clientCaps)
	options := []json.Options{json.Deterministic(true)}
	if marshalers != nil {
		options = append(options, json.WithMarshalers(marshalers))
	}
	encoded, err := json.Marshal(capabilities, options...)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidCapability, err)
	}
	var decoded lsp318.ServerCapabilities
	if err := json.Unmarshal(encoded, &decoded, json.RejectUnknownMembers(true)); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidCapability, err)
	}
	return nil
}

func emptyFileOperation() *lsp318.FileOperationRegistrationOptions {
	return &lsp318.FileOperationRegistrationOptions{Filters: []lsp318.FileOperationFilter{}}
}
