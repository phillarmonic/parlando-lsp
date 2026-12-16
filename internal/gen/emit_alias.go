package gen

import (
	"fmt"
	"strings"
)

func (g *generator) emitAliases() string {
	var b strings.Builder
	for _, d := range g.aliasDefs {
		docLines(&b, "", d.doc.Documentation, d.doc.Deprecated, d.doc.Proposed)
		fmt.Fprintf(&b, "type %s = %s\n\n", d.name, d.target.expr)
		fmt.Fprintf(&b, "func match%s(v jsontext.Value) int { return (%s)(v) }\n\n", d.name, d.target.match)
	}
	return b.String()
}
