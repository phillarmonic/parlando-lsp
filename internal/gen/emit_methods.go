package gen

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/phillarmonic/parlando-lsp/internal/metamodel"
)

func (g *generator) emitMethods() string {
	var b strings.Builder
	b.WriteString("// Typed descriptors for every request and notification method.\n")
	b.WriteString("var (\n")
	for _, d := range g.methodDefs {
		docLines(&b, "\t", d.doc.Documentation, d.doc.Deprecated, d.doc.Proposed)
		if d.notification {
			fmt.Fprintf(&b, "\t%s = protocol.NewNotification[%s](protocol.MethodMeta{\n", d.ident, d.params.expr)
		} else {
			fmt.Fprintf(&b, "\t%s = protocol.NewRequest[%s, %s](protocol.MethodMeta{\n", d.ident, d.params.expr, d.result.expr)
		}
		writeMethodMeta(&b, d)
		b.WriteString("\t})\n\n")
	}
	b.WriteString(")\n")
	return b.String()
}

func writeMethodMeta(b *strings.Builder, d *methodDef) {
	fmt.Fprintf(b, "\t\tMethod: %s,\n", strconv.Quote(d.method))
	fmt.Fprintf(b, "\t\tDirection: %s,\n", directionExpr(d.direction))
	if d.serverCapability != "" {
		fmt.Fprintf(b, "\t\tServerCapability: %s,\n", strconv.Quote(d.serverCapability))
	}
	if d.clientCapability != "" {
		fmt.Fprintf(b, "\t\tClientCapability: %s,\n", strconv.Quote(d.clientCapability))
	}
	if d.runtimeOwned {
		b.WriteString("\t\tRuntimeOwned: true,\n")
	}
	if d.dynamicRegistrationOnly {
		b.WriteString("\t\tDynamicRegistrationOnly: true,\n")
	}
	if d.registrationMethod != "" {
		fmt.Fprintf(b, "\t\tRegistrationMethod: %s,\n", strconv.Quote(d.registrationMethod))
	}
	if d.registrationOptions != nil {
		fmt.Fprintf(b, "\t\tRegistrationOptions: reflect.TypeFor[%s](),\n", d.registrationOptions.expr)
	}
	if d.partialResult != nil {
		fmt.Fprintf(b, "\t\tPartialResult: reflect.TypeFor[%s](),\n", d.partialResult.expr)
	}
	if d.errorData != nil {
		fmt.Fprintf(b, "\t\tErrorData: reflect.TypeFor[%s](),\n", d.errorData.expr)
	}
}

func directionExpr(direction metamodel.Direction) string {
	switch direction {
	case metamodel.ClientToServer:
		return "protocol.ClientToServer"
	case metamodel.ServerToClient:
		return "protocol.ServerToClient"
	case metamodel.Both:
		return "protocol.Both"
	default:
		return "protocol.Direction(" + strconv.Quote(string(direction)) + ")"
	}
}
