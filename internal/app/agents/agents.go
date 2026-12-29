// Package agents says what agents can do over MCP with the platform's own routes, besides everything in core: files too
// large for a tool call. How operations work is in core's docs/pages/agents.html. This package has no rules of its own,
// the routes ask core.
package agents

import (
	_ "embed"

	"github.com/gstamatakis95/argus-knowledge-base/ports/operations"
)

//go:embed uploads.json
var uploadsJSON []byte

// Operations are the catalogues of the platform.
func Operations() []*operations.Catalogue {
	return []*operations.Catalogue{operations.MustLoad(uploadsJSON, nil)}
}
