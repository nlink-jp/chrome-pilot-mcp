// Package toolerr holds the stable error codes chrome-pilot-mcp's tools
// return, for a client to branch on. The error itself is nlink-jp/mcptool's
// (ADR-0010): {code, message, details}.
package toolerr

import "github.com/nlink-jp/mcptool"

const (
	CodeInvalidArguments = mcptool.CodeInvalidArguments

	// Work directory, per organization ADR-021. Split out so a caller can
	// tell "you did not pass one" from "it is not there" from "this server
	// refuses to write there".
	CodeWorkDirRequired    = "work_dir_required"
	CodeWorkDirInvalid     = "work_dir_invalid"
	CodeWorkDirNotFound    = "work_dir_not_found"
	CodeWorkDirNotWritable = "work_dir_not_writable"
	CodeWorkDirDenied      = "work_dir_denied"
	// A file argument outside work_dir, or on the credential blacklist
	// (ADR-021 §7); details.reason says which.
	CodePathNotAllowed      = "path_not_allowed"
	CodeMissingArgument     = mcptool.CodeMissingArgument
	CodeBrowserLaunchFailed = "browser_launch_failed"
	CodeBrowserRestarted    = "browser_restarted"
	CodeBrowserClosed       = "browser_closed"
	CodeAttachFailed        = "attach_failed"
	CodePageNotFound        = "page_not_found"
	CodeElementNotFound     = "element_not_found"
	CodeDialogNotOpen       = "dialog_not_open"
	CodeDialogOpen          = "dialog_open"
	CodeScreencastNotActive = "screencast_not_active"
	CodeScreencastActive    = "screencast_active"
	CodeHostNotAllowed      = "host_not_allowed"
	CodeCDPError            = "cdp_error"
	CodeScriptFailed        = "script_failed"
	CodeTimeout             = "timeout"
	CodeWorkspaceFailed     = "workspace_failed"
)
