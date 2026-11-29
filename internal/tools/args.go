package tools

import (
	"strings"

	"github.com/nlink-jp/mcptool"

	"github.com/nlink-jp/chrome-pilot-mcp/internal/toolerr"
)

// mcptool decodes a call's arguments before a handler runs: an undeclared
// name, a wrong type and a required argument left out are refused there, by
// name (ADR-0010). What remains for a handler is a value that is present but
// says nothing.

// blank refuses a required string that is empty or whitespace only.
func blank(name, value string) error {
	if strings.TrimSpace(value) == "" {
		return mcptool.Errorf(toolerr.CodeInvalidArguments, "%s is required", name).With("argument", name)
	}
	return nil
}

// missing is a required argument that arrived without a value. mcptool
// refuses it first; this is for a direct caller of the handler.
func missing(name string) error {
	return mcptool.Errorf(toolerr.CodeMissingArgument, "missing required argument %q", name).With("argument", name)
}
