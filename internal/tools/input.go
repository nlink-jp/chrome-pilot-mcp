package tools

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/nlink-jp/mcptool"

	"github.com/nlink-jp/chrome-pilot-mcp/internal/toolerr"
)

// resolveUID looks up a snapshot uid. Unknown uids get a hint to re-snapshot
// (uids are invalidated by every take_snapshot).
func (m *Manager) resolveUID(uid string) (uidTarget, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.uids[uid]
	if !ok {
		return uidTarget{}, mcptool.Errorf(toolerr.CodeElementNotFound,
			"unknown uid %q; call take_snapshot and use a uid from the fresh snapshot", uid)
	}
	return t, nil
}

// elementCenter scrolls the node into view and returns the center of its
// content box in CSS pixels.
func (m *Manager) elementCenter(ctx context.Context, t uidTarget) (float64, float64, error) {
	// Best effort; some nodes (e.g. options) do not support it.
	_ = m.rendererCall(ctx, t.sessionID, "DOM.scrollIntoViewIfNeeded", t.nodeParams(), nil)

	var res struct {
		Model struct {
			Content []float64 `json:"content"`
		} `json:"model"`
	}
	err := m.rendererCall(ctx, t.sessionID, "DOM.getBoxModel", t.nodeParams(), &res)
	if err != nil {
		return 0, 0, err
	}
	q := res.Model.Content
	if len(q) != 8 {
		return 0, 0, mcptool.NewError(toolerr.CodeElementNotFound, "element has no layout box (hidden?)")
	}
	return (q[0] + q[2] + q[4] + q[6]) / 4, (q[1] + q[3] + q[5] + q[7]) / 4, nil
}

// mouseClickAt dispatches a click (or double click) at x,y. It stops early
// and reports the dialog when the click opens one, since every further
// event would block on the same dialog.
func (m *Manager) mouseClickAt(ctx context.Context, sessionID string, x, y float64, dblClick bool) (*dialogState, error) {
	move := map[string]any{"type": "mouseMoved", "x": x, "y": y, "button": "none"}
	if d, err := m.callGuarded(ctx, sessionID, "Input.dispatchMouseEvent", move, nil); d != nil || err != nil {
		return d, err
	}
	clicks := 1
	if dblClick {
		clicks = 2
	}
	for i := 1; i <= clicks; i++ {
		for _, typ := range []string{"mousePressed", "mouseReleased"} {
			ev := map[string]any{
				"type": typ, "x": x, "y": y,
				"button": "left", "clickCount": i,
			}
			if d, err := m.callGuarded(ctx, sessionID, "Input.dispatchMouseEvent", ev, nil); d != nil || err != nil {
				return d, err
			}
		}
	}
	return nil, nil
}

// finishInput builds the tool result, appending a fresh snapshot when asked.
func (m *Manager) finishInput(ctx context.Context, p *pageState, result map[string]any, includeSnapshot bool) (any, error) {
	body, _ := json.Marshal(result)
	if !includeSnapshot {
		return mcptool.Blocks([]mcptool.Block{
			{Type: "text", Text: string(body)},
		}...), nil
	}
	text, err := m.snapshotText(ctx, p)
	if err != nil {
		return nil, err
	}
	return mcptool.Blocks([]mcptool.Block{
		{Type: "text", Text: string(body)},
		{Type: "text", Text: text},
	}...), nil
}

// uidCenter resolves a uid on the selected page and returns its center.
func (m *Manager) uidCenter(ctx context.Context, uid string) (*pageState, float64, float64, error) {
	p, err := m.selectedPage(ctx)
	if err != nil {
		return nil, 0, 0, err
	}
	t, err := m.resolveUID(uid)
	if err != nil {
		return nil, 0, 0, err
	}
	callCtx, cancel := context.WithTimeout(ctx, defaultCallTimeout)
	defer cancel()
	x, y, err := m.elementCenter(callCtx, t)
	if err != nil {
		return nil, 0, 0, err
	}
	return p, x, y, nil
}

type clickArgs struct {
	UID             string `json:"uid"`
	DblClick        bool   `json:"dblClick"`
	IncludeSnapshot bool   `json:"includeSnapshot"`
}

func (m *Manager) click(ctx context.Context, args clickArgs) (any, error) {
	if err := blank("uid", args.UID); err != nil {
		return nil, err
	}
	p, x, y, err := m.uidCenter(ctx, args.UID)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, defaultCallTimeout)
	defer cancel()
	dlg, err := m.mouseClickAt(callCtx, sessionOf(p), x, y, args.DblClick)
	if err != nil {
		return nil, err
	}
	res := withDialogNote(map[string]any{"clicked": args.UID, "dblClick": args.DblClick}, dlg)
	if dlg != nil {
		// The page is blocked; a snapshot would block with it.
		return m.finishInput(ctx, p, res, false)
	}
	return m.finishInput(ctx, p, res, args.IncludeSnapshot)
}

func sessionOf(p *pageState) string { return p.sessionID }

type clickAtArgs struct {
	X               *float64 `json:"x"`
	Y               *float64 `json:"y"`
	DblClick        bool     `json:"dblClick"`
	IncludeSnapshot bool     `json:"includeSnapshot"`
}

func (m *Manager) clickAt(ctx context.Context, args clickAtArgs) (any, error) {
	if args.X == nil {
		return nil, missing("x")
	}
	if args.Y == nil {
		return nil, missing("y")
	}
	p, err := m.selectedPage(ctx)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, defaultCallTimeout)
	defer cancel()
	dlg, err := m.mouseClickAt(callCtx, p.sessionID, *args.X, *args.Y, args.DblClick)
	if err != nil {
		return nil, err
	}
	res := withDialogNote(map[string]any{"clickedAt": []float64{*args.X, *args.Y}}, dlg)
	if dlg != nil {
		return m.finishInput(ctx, p, res, false)
	}
	return m.finishInput(ctx, p, res, args.IncludeSnapshot)
}

type hoverArgs struct {
	UID             string `json:"uid"`
	IncludeSnapshot bool   `json:"includeSnapshot"`
}

func (m *Manager) hover(ctx context.Context, args hoverArgs) (any, error) {
	if err := blank("uid", args.UID); err != nil {
		return nil, err
	}
	p, x, y, err := m.uidCenter(ctx, args.UID)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, defaultCallTimeout)
	defer cancel()
	move := map[string]any{"type": "mouseMoved", "x": x, "y": y, "button": "none"}
	if err := m.rendererCall(callCtx, p.sessionID, "Input.dispatchMouseEvent", move, nil); err != nil {
		return nil, err
	}
	return m.finishInput(ctx, p, map[string]any{"hovered": args.UID}, args.IncludeSnapshot)
}

// drag performs a mouse-based drag from one element to another.
//
// Chrome synthesizes a native drag from the mouse sequence, so HTML5
// dragstart/drop handlers do run — verified against a plain div with
// ondragover/ondrop. Only DnD implementations that track raw pointer events
// with their own movement thresholds may need more intermediate moves.
type dragArgs struct {
	FromUID         string `json:"from_uid"`
	ToUID           string `json:"to_uid"`
	IncludeSnapshot bool   `json:"includeSnapshot"`
}

func (m *Manager) drag(ctx context.Context, args dragArgs) (any, error) {
	if err := blank("from_uid", args.FromUID); err != nil {
		return nil, err
	}
	if err := blank("to_uid", args.ToUID); err != nil {
		return nil, err
	}
	p, fx, fy, err := m.uidCenter(ctx, args.FromUID)
	if err != nil {
		return nil, err
	}
	to, err := m.resolveUID(args.ToUID)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, defaultCallTimeout)
	defer cancel()
	tx, ty, err := m.elementCenter(callCtx, to)
	if err != nil {
		return nil, err
	}

	sess := p.sessionID
	steps := []map[string]any{
		{"type": "mouseMoved", "x": fx, "y": fy, "button": "none"},
		{"type": "mousePressed", "x": fx, "y": fy, "button": "left", "clickCount": 1},
		{"type": "mouseMoved", "x": (fx + tx) / 2, "y": (fy + ty) / 2, "button": "left"},
		{"type": "mouseMoved", "x": tx, "y": ty, "button": "left"},
		{"type": "mouseReleased", "x": tx, "y": ty, "button": "left", "clickCount": 1},
	}
	for _, ev := range steps {
		if err := m.conn().Call(callCtx, sess, "Input.dispatchMouseEvent", ev, nil); err != nil {
			return nil, err
		}
	}
	return m.finishInput(ctx, p, map[string]any{"dragged": args.FromUID, "onto": args.ToUID}, args.IncludeSnapshot)
}

// fillFunction is evaluated on the element; it uses the native value setter
// so framework change-tracking (React etc.) observes the update.
const fillFunction = `function(value) {
	const el = this;
	const tag = (el.tagName || '').toLowerCase();
	const fire = () => {
		el.dispatchEvent(new Event('input', {bubbles: true}));
		el.dispatchEvent(new Event('change', {bubbles: true}));
	};
	if (tag === 'select') { el.value = value; fire(); return; }
	if (tag === 'input' && (el.type === 'checkbox' || el.type === 'radio')) {
		const want = value === 'true';
		if (el.checked !== want) el.click();
		return;
	}
	if (tag === 'input' || tag === 'textarea') {
		el.focus();
		const proto = tag === 'textarea' ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
		const desc = Object.getOwnPropertyDescriptor(proto, 'value');
		if (desc && desc.set) desc.set.call(el, value); else el.value = value;
		fire();
		return;
	}
	if (el.isContentEditable) {
		el.focus();
		el.textContent = value;
		el.dispatchEvent(new Event('input', {bubbles: true}));
		return;
	}
	throw new Error('element <' + tag + '> is not fillable');
}`

// fillElement fills one uid with a value.
func (m *Manager) fillElement(ctx context.Context, uid, value string) error {
	t, err := m.resolveUID(uid)
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, defaultCallTimeout)
	defer cancel()

	var resolved struct {
		Object struct {
			ObjectID string `json:"objectId"`
		} `json:"object"`
	}
	err = m.rendererCall(callCtx, t.sessionID, "DOM.resolveNode", t.nodeParams(), &resolved)
	if err != nil {
		return err
	}

	var res struct {
		ExceptionDetails *struct {
			Exception *struct {
				Description string `json:"description"`
			} `json:"exception"`
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	err = m.rendererCall(callCtx, t.sessionID, "Runtime.callFunctionOn", map[string]any{
		"objectId":            resolved.Object.ObjectID,
		"functionDeclaration": fillFunction,
		"arguments":           []map[string]any{{"value": value}},
	}, &res)
	if err != nil {
		return err
	}
	if res.ExceptionDetails != nil {
		desc := res.ExceptionDetails.Text
		if res.ExceptionDetails.Exception != nil && res.ExceptionDetails.Exception.Description != "" {
			desc = res.ExceptionDetails.Exception.Description
		}
		return mcptool.Errorf(toolerr.CodeScriptFailed, "fill %s: %s", uid, desc)
	}
	return nil
}

type fillArgs struct {
	UID             string  `json:"uid"`
	Value           *string `json:"value"`
	IncludeSnapshot bool    `json:"includeSnapshot"`
}

func (m *Manager) fill(ctx context.Context, args fillArgs) (any, error) {
	if err := blank("uid", args.UID); err != nil {
		return nil, err
	}
	if args.Value == nil { // "" is a value: it clears the field
		return nil, missing("value")
	}
	p, err := m.selectedPage(ctx)
	if err != nil {
		return nil, err
	}
	if err := m.fillElement(ctx, args.UID, *args.Value); err != nil {
		return nil, err
	}
	return m.finishInput(ctx, p, map[string]any{"filled": args.UID}, args.IncludeSnapshot)
}

type fillFormArgs struct {
	Elements []struct {
		UID   string  `json:"uid"`
		Value *string `json:"value"` // "" is a value (it clears the field); left out is not
	} `json:"elements"`
	IncludeSnapshot bool `json:"includeSnapshot"`
}

func (m *Manager) fillForm(ctx context.Context, args fillFormArgs) (any, error) {
	if len(args.Elements) == 0 {
		return nil, mcptool.NewError(toolerr.CodeInvalidArguments, "elements is empty; name at least one element to fill").With("argument", "elements")
	}
	for i, e := range args.Elements {
		if strings.TrimSpace(e.UID) == "" {
			return nil, mcptool.Errorf(toolerr.CodeInvalidArguments, "elements[%d].uid is required", i).With("argument", "elements")
		}
		if e.Value == nil {
			return nil, mcptool.Errorf(toolerr.CodeInvalidArguments, "elements[%d].value is required (\"\" clears the field)", i).With("argument", "elements")
		}
	}
	p, err := m.selectedPage(ctx)
	if err != nil {
		return nil, err
	}
	// Every uid is looked up before any field is filled, so a stale one late
	// in the list does not leave the form half filled.
	for _, e := range args.Elements {
		if _, err := m.resolveUID(e.UID); err != nil {
			return nil, err
		}
	}
	for _, e := range args.Elements {
		if err := m.fillElement(ctx, e.UID, *e.Value); err != nil {
			return nil, err
		}
	}
	return m.finishInput(ctx, p, map[string]any{"filled": len(args.Elements)}, args.IncludeSnapshot)
}

type typeTextArgs struct {
	Text      *string `json:"text"`
	SubmitKey string  `json:"submitKey"`
}

func (m *Manager) typeText(ctx context.Context, args typeTextArgs) (any, error) {
	if args.Text == nil {
		return nil, missing("text")
	}
	// A bad submitKey is refused before anything is typed.
	if args.SubmitKey != "" {
		if _, _, err := parseKeyCombo(args.SubmitKey); err != nil {
			return nil, named(err, "submitKey")
		}
	}
	p, err := m.selectedPage(ctx)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, defaultCallTimeout)
	defer cancel()
	dlg, err := m.callGuarded(callCtx, p.sessionID, "Input.insertText", map[string]any{"text": *args.Text}, nil)
	if err != nil {
		return nil, err
	}
	if dlg == nil && args.SubmitKey != "" {
		dlg, err = m.pressKeyCombo(callCtx, p.sessionID, args.SubmitKey)
		if err != nil {
			return nil, err
		}
	}
	return withDialogNote(map[string]any{"typed": *args.Text}, dlg), nil
}

type pressKeyArgs struct {
	Key             string `json:"key"`
	IncludeSnapshot bool   `json:"includeSnapshot"`
}

func (m *Manager) pressKey(ctx context.Context, args pressKeyArgs) (any, error) {
	if err := blank("key", args.Key); err != nil {
		return nil, err
	}
	if _, _, err := parseKeyCombo(args.Key); err != nil {
		return nil, named(err, "key")
	}
	p, err := m.selectedPage(ctx)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, defaultCallTimeout)
	defer cancel()
	dlg, err := m.pressKeyCombo(callCtx, p.sessionID, args.Key)
	if err != nil {
		return nil, err
	}
	res := withDialogNote(map[string]any{"pressed": args.Key}, dlg)
	if dlg != nil {
		return m.finishInput(ctx, p, res, false)
	}
	return m.finishInput(ctx, p, res, args.IncludeSnapshot)
}

type uploadFileArgs struct {
	UID             string `json:"uid"`
	FilePath        string `json:"filePath"`
	WorkDir         string `json:"work_dir"`
	IncludeSnapshot bool   `json:"includeSnapshot"`
}

func (m *Manager) uploadFile(ctx context.Context, args uploadFileArgs) (any, error) {
	if err := blank("uid", args.UID); err != nil {
		return nil, err
	}
	if err := blank("filePath", args.FilePath); err != nil {
		return nil, err
	}
	wsRoot, err := m.workDir(ctx, args.WorkDir)
	if err != nil {
		return nil, err
	}
	path, err := inputUnder(wsRoot, args.FilePath, m.resolver())
	if err != nil {
		return nil, err
	}
	p, err := m.selectedPage(ctx)
	if err != nil {
		return nil, err
	}
	t, err := m.resolveUID(args.UID)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, defaultCallTimeout)
	defer cancel()
	fileParams := t.nodeParams()
	fileParams["files"] = []string{path}
	err = m.rendererCall(callCtx, t.sessionID, "DOM.setFileInputFiles", fileParams, nil)
	if err != nil {
		return nil, err
	}
	return m.finishInput(ctx, p, map[string]any{"uploaded": path, "to": args.UID}, args.IncludeSnapshot)
}

type handleDialogArgs struct {
	Action     string `json:"action"`
	PromptText string `json:"promptText"`
}

func (m *Manager) handleDialog(ctx context.Context, args handleDialogArgs) (any, error) {
	if args.Action != "accept" && args.Action != "dismiss" {
		return nil, mcptool.Errorf(toolerr.CodeInvalidArguments, "action must be accept or dismiss, got %q", args.Action).With("argument", "action")
	}
	if err := m.ensureIfStarted(ctx); err != nil {
		return nil, err
	}
	// Do not use selectedPage here: it refreshes via CDP calls that can be
	// blocked while a dialog is open on some targets. Use the cached session.
	m.mu.Lock()
	p := m.pageByTargetLocked(m.selected)
	var shown pageState
	if p != nil {
		shown = *p
	}
	m.mu.Unlock()
	if p == nil || p.sessionID == "" {
		return nil, mcptool.NewError(toolerr.CodeDialogNotOpen, "no attached page")
	}

	m.col.mu.Lock()
	dlg := m.col.dialogs[p.sessionID]
	m.col.mu.Unlock()
	if dlg == nil {
		return nil, mcptool.NewError(toolerr.CodeDialogNotOpen, "no dialog is open on the selected page")
	}

	params := map[string]any{"accept": args.Action == "accept"}
	if args.PromptText != "" {
		params["promptText"] = args.PromptText
	}
	callCtx, cancel := context.WithTimeout(ctx, defaultCallTimeout)
	defer cancel()
	if err := m.conn().Call(callCtx, p.sessionID, "Page.handleJavaScriptDialog", params, nil); err != nil {
		return nil, err
	}
	m.col.mu.Lock()
	delete(m.col.dialogs, p.sessionID)
	m.col.mu.Unlock()
	out := map[string]any{"handled": args.Action, "dialogType": dlg.Type, "message": dlg.Message}
	// Handled either way, so the page is not left blocked; but a page showing
	// a local file no grant covers does not get its words out (ADR-0008).
	// p.url is the last reported one: a refresh may block behind the dialog.
	if m.refuseUngrantedLocal(&shown) != nil {
		out["message"] = ""
		out["note"] = "the message is withheld: the page shows a local file no call opened under its work_dir"
	}
	return out, nil
}

// ---- key dispatch ----

type keyDef struct {
	key     string
	code    string
	keyCode int
	text    string
}

// namedKeys covers the non-printable keys agents actually use.
var namedKeys = map[string]keyDef{
	"enter":      {"Enter", "Enter", 13, "\r"},
	"tab":        {"Tab", "Tab", 9, ""},
	"escape":     {"Escape", "Escape", 27, ""},
	"backspace":  {"Backspace", "Backspace", 8, ""},
	"delete":     {"Delete", "Delete", 46, ""},
	"arrowup":    {"ArrowUp", "ArrowUp", 38, ""},
	"arrowdown":  {"ArrowDown", "ArrowDown", 40, ""},
	"arrowleft":  {"ArrowLeft", "ArrowLeft", 37, ""},
	"arrowright": {"ArrowRight", "ArrowRight", 39, ""},
	"home":       {"Home", "Home", 36, ""},
	"end":        {"End", "End", 35, ""},
	"pageup":     {"PageUp", "PageUp", 33, ""},
	"pagedown":   {"PageDown", "PageDown", 34, ""},
	"space":      {" ", "Space", 32, " "},
}

var modifierBits = map[string]int{
	"alt": 1, "control": 2, "ctrl": 2, "meta": 4, "cmd": 4, "shift": 8,
}

// parseKeyCombo splits "Control+Shift+R" (also "Control++" for the '+' key)
// into modifier bits and the final key definition.
func parseKeyCombo(combo string) (int, keyDef, error) {
	// "Control++" → modifier prefix "Control", key "+".
	keyPart := combo
	modPart := ""
	if i := strings.LastIndex(combo, "+"); i > 0 {
		modPart, keyPart = combo[:i], combo[i+1:]
		if keyPart == "" { // trailing '+' means the key is '+'
			keyPart = "+"
			modPart = strings.TrimSuffix(modPart, "+")
		}
	}
	mods := 0
	if modPart != "" {
		for _, tok := range strings.Split(modPart, "+") {
			bit, ok := modifierBits[strings.ToLower(tok)]
			if !ok {
				return 0, keyDef{}, mcptool.Errorf(toolerr.CodeInvalidArguments, "unknown modifier %q in %q", tok, combo)
			}
			mods |= bit
		}
	}
	if def, ok := namedKeys[strings.ToLower(keyPart)]; ok {
		return mods, def, nil
	}
	r := []rune(keyPart)
	if len(r) != 1 {
		return 0, keyDef{}, mcptool.Errorf(toolerr.CodeInvalidArguments, "unknown key %q in %q", keyPart, combo)
	}
	ch := string(r[0])
	upper := strings.ToUpper(ch)
	return mods, keyDef{key: ch, code: "Key" + upper, keyCode: int(upper[0]), text: ch}, nil
}

// editCommands maps modifier shortcuts to the browser edit command that a
// real key press would trigger. CDP's synthetic key events bypass the
// browser's shortcut handling, so without the explicit `commands` field
// Control/Meta+A would not select anything (found by E2E on macOS).
func editCommands(mods int, key string) []string {
	if mods&(2|4) == 0 { // needs Control or Meta
		return nil
	}
	switch strings.ToLower(key) {
	case "a":
		return []string{"selectAll"}
	case "c":
		return []string{"copy"}
	case "v":
		return []string{"paste"}
	case "x":
		return []string{"cut"}
	case "z":
		return []string{"undo"}
	case "y":
		return []string{"redo"}
	default:
		return nil
	}
}

// pressKeyCombo dispatches keyDown+keyUp for a combo like "Control+A". It
// reports a dialog opened by the key press (Enter submitting a form that
// calls confirm(), say) instead of blocking on it.
func (m *Manager) pressKeyCombo(ctx context.Context, sessionID, combo string) (*dialogState, error) {
	mods, def, err := parseKeyCombo(combo)
	if err != nil {
		return nil, err
	}
	down := map[string]any{
		"type": "rawKeyDown", "modifiers": mods,
		"key": def.key, "code": def.code,
		"windowsVirtualKeyCode": def.keyCode, "nativeVirtualKeyCode": def.keyCode,
	}
	if cmds := editCommands(mods, def.key); cmds != nil {
		down["commands"] = cmds
	}
	// Plain printable keys (no Control/Meta) produce text.
	if def.text != "" && mods&(2|4) == 0 {
		down["type"] = "keyDown"
		down["text"] = def.text
	}
	if d, err := m.callGuarded(ctx, sessionID, "Input.dispatchKeyEvent", down, nil); d != nil || err != nil {
		return d, err
	}
	up := map[string]any{
		"type": "keyUp", "modifiers": mods,
		"key": def.key, "code": def.code,
		"windowsVirtualKeyCode": def.keyCode, "nativeVirtualKeyCode": def.keyCode,
	}
	return m.callGuarded(ctx, sessionID, "Input.dispatchKeyEvent", up, nil)
}
