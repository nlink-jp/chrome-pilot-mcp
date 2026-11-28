package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nlink-jp/chrome-pilot-mcp/internal/mcpserver"
	"github.com/nlink-jp/chrome-pilot-mcp/internal/toolerr"
)

// snapshotCharBudget caps take_snapshot output so a huge page cannot flood
// the client context (truncated with a note).
const snapshotCharBudget = 100_000

// inlineImageBudget caps the base64 payload returned inline as MCP image
// content; larger screenshots are file-only.
const inlineImageBudget = 4 << 20

func (m *Manager) evaluateScript(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Function string `json:"function"`
		Timeout  int    `json:"timeout"`
	}
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.Function == "" {
		return nil, toolerr.New(toolerr.CodeMissingArgument, "function is required")
	}
	p, err := m.selectedPage(ctx)
	if err != nil {
		return nil, err
	}
	// A dialog that was already open is a precondition failure, distinct
	// from one this script opens (reported below as a note on the result).
	if d := m.openDialog(p.sessionID); d != nil {
		return nil, toolerr.Newf(toolerr.CodeDialogOpen,
			"a %s dialog is open and the page is blocked; call handle_dialog to continue", d.Type).
			WithDetails(map[string]any{"dialogType": d.Type, "message": d.Message})
	}

	callCtx, cancel := context.WithTimeout(ctx, timeoutFromMS(args.Timeout, defaultCallTimeout))
	defer cancel()
	var res struct {
		Result struct {
			Type        string          `json:"type"`
			Value       json.RawMessage `json:"value"`
			Description string          `json:"description"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception *struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	// A script that calls alert()/confirm() blocks the renderer, so guard
	// this the same way input dispatch is guarded.
	dlg, err := m.callGuarded(callCtx, p.sessionID, "Runtime.evaluate", map[string]any{
		"expression":    "(" + args.Function + ")()",
		"returnByValue": true,
		"awaitPromise":  true,
		"userGesture":   true,
	}, &res)
	if err != nil {
		return nil, err
	}
	if dlg != nil {
		return withDialogNote(map[string]any{"type": "interrupted"}, dlg), nil
	}
	if res.ExceptionDetails != nil {
		desc := res.ExceptionDetails.Text
		if res.ExceptionDetails.Exception != nil && res.ExceptionDetails.Exception.Description != "" {
			desc = res.ExceptionDetails.Exception.Description
		}
		return nil, toolerr.New(toolerr.CodeScriptFailed, desc)
	}
	out := map[string]any{"type": res.Result.Type}
	if res.Result.Value != nil {
		out["value"] = res.Result.Value
	} else if res.Result.Description != "" {
		out["description"] = res.Result.Description
	}
	return out, nil
}

func (m *Manager) takeScreenshot(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Format   string `json:"format"`
		Quality  int    `json:"quality"`
		FullPage bool   `json:"fullPage"`
		WorkDir  string `json:"work_dir"`
	}
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	wsRoot, err := m.workDir(ctx, args.WorkDir)
	if err != nil {
		return nil, err
	}
	format := args.Format
	switch format {
	case "":
		format = "png"
	case "png", "jpeg":
	default:
		return nil, toolerr.Newf(toolerr.CodeInvalidArguments, "format must be png or jpeg, got %q", format)
	}

	p, err := m.selectedPage(ctx)
	if err != nil {
		return nil, err
	}

	params := map[string]any{"format": format}
	if format == "jpeg" && args.Quality > 0 {
		params["quality"] = args.Quality
	}
	if args.FullPage {
		params["captureBeyondViewport"] = true
	}
	callCtx, cancel := context.WithTimeout(ctx, defaultCallTimeout)
	defer cancel()
	var res struct {
		Data string `json:"data"`
	}
	if err := m.rendererCall(callCtx, p.sessionID, "Page.captureScreenshot", params, &res); err != nil {
		return nil, err
	}
	img, err := base64.StdEncoding.DecodeString(res.Data)
	if err != nil {
		return nil, toolerr.Newf(toolerr.CodeCDPError, "decode screenshot data: %v", err)
	}

	ext := format
	if ext == "jpeg" {
		ext = "jpg"
	}
	name := fmt.Sprintf("shot-%s.%s", time.Now().Format("20060102-150405.000"), ext)
	// Through an os.Root on work_dir, so a screenshots/ that is a link out of
	// it is refused rather than followed (ADR-0006).
	rel := filepath.Join("screenshots", name)
	path := filepath.Join(wsRoot, rel)
	root, err := os.OpenRoot(wsRoot)
	if err != nil {
		return nil, toolerr.Newf(toolerr.CodeWorkspaceFailed, "open work_dir: %v", err)
	}
	defer func() { _ = root.Close() }()
	// A cancelled call writes no screenshot: the caller is no longer waiting
	// for the file (server-migration §5).
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := writeUnder(root, rel, m.resolver(), func(w io.Writer) error { _, err := w.Write(img); return err }); err != nil {
		return nil, writeFailure(err, "write screenshot")
	}

	meta, _ := json.Marshal(map[string]any{"path": path, "bytes": len(img), "format": format})
	content := []mcpserver.ContentBlock{{Type: "text", Text: string(meta)}}
	if len(res.Data) <= inlineImageBudget {
		content = append(content, mcpserver.ContentBlock{
			Type:     "image",
			Data:     res.Data,
			MimeType: "image/" + format,
		})
	}
	return mcpserver.RawResult{Content: content}, nil
}

// ---- take_snapshot ----

type axNode struct {
	NodeID           string       `json:"nodeId"`
	Ignored          bool         `json:"ignored"`
	Role             *axValue     `json:"role"`
	Name             *axValue     `json:"name"`
	Value            *axValue     `json:"value"`
	Properties       []axProperty `json:"properties"`
	ChildIDs         []string     `json:"childIds"`
	BackendDOMNodeID int64        `json:"backendDOMNodeId"`
	ParentID         string       `json:"parentId"`
}

type axProperty struct {
	Name  string   `json:"name"`
	Value *axValue `json:"value"`
}

type axValue struct {
	Value any `json:"value"`
}

func (v *axValue) str() string {
	if v == nil {
		return ""
	}
	s, _ := v.Value.(string)
	return s
}

// reportedProperties are the states rendered next to a node. checked is the
// one an agent cannot otherwise see: a checkbox looked identical before and
// after being ticked, so verifying a toggle needed evaluate_script. disabled
// explains why an element does not respond to a click.
var reportedProperties = []string{"checked", "disabled"}

// stateSuffix renders the reported properties of a node, e.g. ` checked=true`.
func (n axNode) stateSuffix() string {
	var sb strings.Builder
	for _, want := range reportedProperties {
		for _, p := range n.Properties {
			if p.Name != want || p.Value == nil {
				continue
			}
			switch v := p.Value.Value.(type) {
			case bool:
				// Chrome reports disabled=false on everything; only the
				// interesting direction is worth the space.
				if want == "disabled" && !v {
					continue
				}
				sb.WriteString(fmt.Sprintf(" %s=%t", want, v))
			case string:
				// Tri-state checkboxes report "mixed"/"true"/"false".
				if v == "false" && want == "disabled" {
					continue
				}
				sb.WriteString(fmt.Sprintf(" %s=%s", want, v))
			}
		}
	}
	return sb.String()
}

func (m *Manager) takeSnapshot(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct{}
	if err := decodeArgs(raw, &args); err != nil {
		return nil, err
	}
	p, err := m.selectedPage(ctx)
	if err != nil {
		return nil, err
	}
	text, err := m.snapshotText(ctx, p)
	if err != nil {
		return nil, err
	}
	return mcpserver.RawResult{Content: []mcpserver.ContentBlock{
		{Type: "text", Text: text},
	}}, nil
}

// snapshotText captures a fresh a11y snapshot of p, re-seeds the uid map,
// and returns the rendered tree (with header).
func (m *Manager) snapshotText(ctx context.Context, p *pageState) (string, error) {
	callCtx, cancel := context.WithTimeout(ctx, defaultCallTimeout)
	defer cancel()
	if err := m.rendererCall(callCtx, p.sessionID, "Accessibility.enable", nil, nil); err != nil {
		return "", err
	}
	var res struct {
		Nodes []axNode `json:"nodes"`
	}
	if err := m.rendererCall(callCtx, p.sessionID, "Accessibility.getFullAXTree", nil, &res); err != nil {
		return "", err
	}

	m.mu.Lock()
	m.snapshotSeq++
	seq := m.snapshotSeq
	// A new snapshot invalidates old uids.
	m.uids = make(map[string]uidTarget)
	m.mu.Unlock()

	text, uids, nextCounter := formatAXTree(res.Nodes, seq)

	m.mu.Lock()
	for uid, backendID := range uids {
		m.uids[uid] = uidTarget{backendNodeID: backendID, sessionID: p.sessionID}
	}
	m.mu.Unlock()

	// Elements that are clickable but carry no accessible name never reach
	// the accessibility tree (icon-only buttons, empty click targets), which
	// would leave them unreachable by uid. Recover them from the DOM and
	// list them separately.
	extra, err := m.extraInteractiveNodes(callCtx, p, seq, nextCounter)
	if err != nil {
		// Never fail a snapshot over the supplementary pass; the tree is
		// still useful without it.
		m.logger.Warn("extra interactive nodes", "err", err)
	} else if extra != "" {
		text += extra
	}

	return fmt.Sprintf("Page snapshot (url: %s)\n", p.url) + text, nil
}

// formatAXTree renders the flat AX node list as an indented uid-tagged tree.
// It returns the rendered text, the uid → backendDOMNodeId map, and the next
// free uid counter so a supplementary pass can keep numbering where this one
// stopped.
func formatAXTree(nodes []axNode, seq int) (string, map[string]int64, int) {
	byID := make(map[string]axNode, len(nodes))
	isChild := make(map[string]bool)
	for _, n := range nodes {
		byID[n.NodeID] = n
		for _, c := range n.ChildIDs {
			isChild[c] = true
		}
	}

	var sb strings.Builder
	uids := make(map[string]int64)
	counter := 0
	truncated := false

	var walk func(id string, depth int)
	walk = func(id string, depth int) {
		if truncated {
			return
		}
		n, ok := byID[id]
		if !ok {
			return
		}
		role := n.Role.str()
		// Skip noise nodes but keep walking their children at the same depth.
		if n.Ignored || role == "InlineTextBox" || role == "none" || role == "generic" && n.Name.str() == "" {
			for _, c := range n.ChildIDs {
				walk(c, depth)
			}
			return
		}
		counter++
		uid := fmt.Sprintf("%d_%d", seq, counter)
		if n.BackendDOMNodeID != 0 {
			uids[uid] = n.BackendDOMNodeID
		}
		line := strings.Repeat("  ", depth) + "uid=" + uid + " " + role
		if name := n.Name.str(); name != "" {
			line += fmt.Sprintf(" %q", name)
		}
		if val := n.Value.str(); val != "" {
			line += fmt.Sprintf(" value=%q", val)
		}
		line += n.stateSuffix()
		sb.WriteString(line)
		sb.WriteByte('\n')
		if sb.Len() > snapshotCharBudget {
			truncated = true
			return
		}
		for _, c := range n.ChildIDs {
			walk(c, depth+1)
		}
	}

	for _, n := range nodes {
		if !isChild[n.NodeID] {
			walk(n.NodeID, 0)
		}
	}
	if truncated {
		sb.WriteString("... (snapshot truncated at char budget)\n")
	}
	return sb.String(), uids, counter + 1
}
