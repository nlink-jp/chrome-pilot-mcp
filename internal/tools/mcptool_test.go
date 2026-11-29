package tools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/mcptool"
	"github.com/nlink-jp/mcptool/tooltest"

	"github.com/nlink-jp/chrome-pilot-mcp/internal/browser"
	"github.com/nlink-jp/chrome-pilot-mcp/internal/cdp"
	"github.com/nlink-jp/chrome-pilot-mcp/internal/toolerr"
)

// Every tool refuses an argument it does not declare, by name, before it
// runs (organization ADR-021 §4): an unknown name and a declared name spelt
// in another case are both refused as invalid_arguments, and Chrome is never
// reached. Before ADR-0010 a name in another case was accepted.
func TestEveryToolRefusesAnUndeclaredArgumentByName(t *testing.T) {
	f := newFakeChrome(t, "about:blank")
	m := newTestManager(t, Config{}, f)
	cl := tooltest.Open(t, testServer(m))
	tools := registeredTools(t)
	for _, tool := range tools {
		for _, c := range []struct{ args, name string }{
			{`{"no_such_argument":1}`, "no_such_argument"},
			{`{"Work_dir":"/tmp"}`, "Work_dir"},
		} {
			r := tooltest.Call(t, cl, tool.Name, c.args)
			te, ok := tooltest.ToolError(r)
			if !ok || te.Code != "invalid_arguments" || te.Details["argument"] != c.name {
				t.Errorf("%s %s: %+v", tool.Name, c.args, te)
			}
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) != 0 {
		t.Errorf("a refused call reached Chrome: %v", f.calls)
	}
}

// ADR-030 §7: the real tools against the three probe clients, and ADR-021
// §10's schema contract.
func TestTheProbesAndTheSchemaContract(t *testing.T) {
	f := newFakeChrome(t, "about:blank")
	build := testServer(newTestManager(t, Config{}, f))
	tooltest.ProbeMatrix(t, build)
	tooltest.SchemaContract(t, build(t), tooltest.Contract{PathTools: []string{"take_screenshot", "screencast_start", "upload_file"}})
}

// A tool's result goes out on one line with < > & as written (ADR-0010).
func TestResultsAreWrittenUnescaped(t *testing.T) {
	f := newFakeChrome(t, "https://x.test/?q=<b>&r=1")
	cl := tooltest.Open(t, testServer(newTestManager(t, Config{}, f)))
	r := tooltest.Call(t, cl, "list_pages", `{}`)
	text := string(r.Content[0])
	if r.IsError || !strings.Contains(text, "q=<b>&r=1") || strings.Contains(text, "u003c") || strings.Contains(text, "u0026") {
		t.Errorf("isError %v, %s", r.IsError, text)
	}
}

// Every refusal made before Chrome is asked, answered whole: code, message
// and details. A required argument left out is mcptool's missing_argument; a
// present one that says nothing (empty, whitespace) is invalid_arguments, both
// naming the argument (ADR-0010). None of them reaches Chrome.
func TestRefusalsAreAnsweredWhole(t *testing.T) {
	f := newFakeChrome(t, "about:blank")
	cl := tooltest.Open(t, testServer(newTestManager(t, Config{}, f)))
	for _, tc := range []struct{ tool, args, want string }{
		{"click", `{}`, `{"code":"missing_argument","message":"missing required argument \"uid\"","details":{"argument":"uid"}}`},
		{"click", `{"uid":""}`, `{"code":"invalid_arguments","message":"uid is required","details":{"argument":"uid"}}`},
		{"hover", `{"uid":"  "}`, `{"code":"invalid_arguments","message":"uid is required","details":{"argument":"uid"}}`},
		{"drag", `{"from_uid":"1_1","to_uid":"\t"}`, `{"code":"invalid_arguments","message":"to_uid is required","details":{"argument":"to_uid"}}`},
		{"fill", `{"uid":"1_1"}`, `{"code":"missing_argument","message":"missing required argument \"value\"","details":{"argument":"value"}}`},
		{"fill_form", `{"elements":[]}`, `{"code":"invalid_arguments","message":"elements is empty; name at least one element to fill","details":{"argument":"elements"}}`},
		{"fill_form", `{"elements":[{"uid":" ","value":"x"}]}`, `{"code":"invalid_arguments","message":"elements[0].uid is required","details":{"argument":"elements"}}`},
		{"type_text", `{}`, `{"code":"missing_argument","message":"missing required argument \"text\"","details":{"argument":"text"}}`},
		{"press_key", `{"key":""}`, `{"code":"invalid_arguments","message":"key is required","details":{"argument":"key"}}`},
		{"evaluate_script", `{"function":" "}`, `{"code":"invalid_arguments","message":"function is required","details":{"argument":"function"}}`},
		{"navigate_page", `{"url":""}`, `{"code":"invalid_arguments","message":"url is required","details":{"argument":"url"}}`},
		{"select_page", `{}`, `{"code":"missing_argument","message":"missing required argument \"pageIdx\"","details":{"argument":"pageIdx"}}`},
		{"wait_for", `{}`, `{"code":"missing_argument","message":"one of text or selector is required","details":{"one_of":["text","selector"]}}`},
		{"wait_for", `{"text":"a","selector":"b"}`, `{"code":"invalid_arguments","message":"text and selector are mutually exclusive","details":{"one_of":["text","selector"]}}`},
		{"wait_for", `{"selector":"  "}`, `{"code":"invalid_arguments","message":"selector is required","details":{"argument":"selector"}}`},
		{"resize_page", `{"width":0,"height":600}`, `{"code":"invalid_arguments","message":"width must be a positive integer","details":{"argument":"width"}}`},
		{"upload_file", `{"uid":"1_1","filePath":" ","work_dir":"/tmp"}`, `{"code":"invalid_arguments","message":"filePath is required","details":{"argument":"filePath"}}`},
		{"get_console_message", `{"msgid":"1"}`, `{"code":"invalid_arguments","message":"argument \"msgid\" must be an integer","details":{"argument":"msgid"}}`},
		{"drag", `{"from_uid":"","to_uid":"1_2"}`, `{"code":"invalid_arguments","message":"from_uid is required","details":{"argument":"from_uid"}}`},
		{"upload_file", `{"uid":" ","filePath":"f","work_dir":"/tmp"}`, `{"code":"invalid_arguments","message":"uid is required","details":{"argument":"uid"}}`},
		{"resize_page", `{"width":800,"height":-1}`, `{"code":"invalid_arguments","message":"height must be a positive integer","details":{"argument":"height"}}`},
		{"resize_page", `{"width":1.5,"height":600}`, `{"code":"invalid_arguments","message":"argument \"width\" must be an integer","details":{"argument":"width"}}`},
		{"fill_form", `{"elements":[{"uid":"1_1"}]}`, `{"code":"invalid_arguments","message":"elements[0].value is required (\"\" clears the field)","details":{"argument":"elements"}}`},
		{"handle_dialog", `{"action":"close"}`, `{"code":"invalid_arguments","message":"action must be accept or dismiss, got \"close\"","details":{"argument":"action"}}`},
		{"press_key", `{"key":"Hyper+A"}`, `{"code":"invalid_arguments","message":"unknown modifier \"Hyper\" in \"Hyper+A\"","details":{"argument":"key"}}`},
		{"type_text", `{"text":"x","submitKey":"Nope"}`, `{"code":"invalid_arguments","message":"unknown key \"Nope\" in \"Nope\"","details":{"argument":"submitKey"}}`},
		{"emulate", `{"colorScheme":"dark","viewport":"bad"}`, `{"code":"invalid_arguments","message":"viewport must be WxH[xDPR][,mobile][,touch][,landscape], got \"bad\"","details":{"argument":"viewport"}}`},
		{"emulate", `{"geolocation":"91,0"}`, `{"code":"invalid_arguments","message":"geolocation out of range: \"91,0\"","details":{"argument":"geolocation"}}`},
		{"emulate", `{"extraHttpHeaders":"[1]"}`, `{"code":"invalid_arguments","message":"extraHttpHeaders must be a JSON object string such as {\"X-Custom\":\"value\"}: json: cannot unmarshal array into Go value of type map[string]string","details":{"argument":"extraHttpHeaders"}}`},
		{"emulate", `{"networkConditions":"5G"}`, `{"code":"invalid_arguments","message":"unknown networkConditions \"5G\"","details":{"argument":"networkConditions"}}`},
		{"wait_for", `{"selector":".x","state":"gone"}`, `{"code":"invalid_arguments","message":"state must be visible, hidden, present, or absent (got \"gone\")","details":{"argument":"state"}}`},
		{"screencast_start", `{"filePath":"x.mp4","work_dir":"/tmp"}`, `{"code":"invalid_arguments","message":"filePath must end in .gif (this implementation records animated GIF, not webm/mp4): \"x.mp4\"","details":{"argument":"filePath"}}`},
	} {
		r := tooltest.Call(t, cl, tc.tool, tc.args)
		var b struct{ Text string }
		_ = json.Unmarshal(r.Content[0], &b)
		if !r.IsError || b.Text != tc.want {
			t.Errorf("%s %s:\n got %s\nwant %s", tc.tool, tc.args, b.Text, tc.want)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) != 0 {
		t.Errorf("a refusal reached Chrome: %v", f.calls)
	}
}

// The work directory reaches a handler through mcptool's resolver (ADR-0010,
// migration policy §2.4): a call that names it only in _meta works there,
// the argument wins over _meta, and a call with neither is
// work_dir_required with the hint this server always gave. A required
// work_dir in the schema does not turn the _meta-only call away.
func TestTheWorkDirComesFromTheArgumentOrMeta(t *testing.T) {
	f := newFakeChrome(t, "about:blank")
	f.overrides["Page.captureScreenshot"] = func(string, map[string]any) (any, string) {
		return map[string]any{"data": "iVBORw0KGgo="}, ""
	}
	cl := tooltest.Open(t, testServer(newTestManager(t, Config{}, f)))
	call := func(args string, meta map[string]any) (map[string]any, string) {
		t.Helper()
		r, err := cl.CallTool(ctxT(t), "take_screenshot", json.RawMessage(args), meta)
		if err != nil {
			t.Fatal(err)
		}
		var b struct{ Text string }
		_ = json.Unmarshal(r.Content[0], &b)
		if r.IsError {
			return nil, b.Text
		}
		var m map[string]any
		_ = json.Unmarshal([]byte(b.Text), &m)
		return m, ""
	}
	byMeta, byArg := resolvedTempDir(t), resolvedTempDir(t)
	if m, e := call(`{}`, map[string]any{"jp.nlink/work_dir": byMeta}); e != "" || !strings.HasPrefix(m["path"].(string), byMeta+"/") {
		t.Errorf("_meta only: %v %s", m, e)
	}
	if m, e := call(`{"work_dir":`+quote(byArg)+`}`, map[string]any{"jp.nlink/work_dir": byMeta}); e != "" || !strings.HasPrefix(m["path"].(string), byArg+"/") {
		t.Errorf("argument and _meta: %v %s", m, e)
	}
	_, e := call(`{}`, nil)
	if e != `{"code":"work_dir_required","message":"work_dir is required: pass the absolute path of a directory you can read back (your session or working directory). Results come back as paths, and a path you cannot open is worth nothing."}` {
		t.Errorf("neither: %s", e)
	}
}

// A Chrome that went away is replaced on the next call: that call is
// browser_restarted, retryable, and says what was lost; the old pages and
// uids are forgotten, and the call after it works on the new Chrome. Before,
// every call failed with "cdp: connection closed" until the server restarted.
func TestAChromeThatWentAwayIsReplaced(t *testing.T) {
	var fakes []*fakeChrome
	m := newManagerWithConnect(Config{}, func(ctx context.Context) (*cdp.Client, *browser.Browser, error) {
		f := newFakeChrome(t, "https://example.com/")
		fakes = append(fakes, f)
		return cdp.New(f), nil, nil
	})
	t.Cleanup(m.Shutdown)
	if _, err := callTool(t, m.takeSnapshot, `{}`); err != nil {
		t.Fatal(err)
	}
	if len(m.uids) == 0 {
		t.Fatal("the snapshot recorded no uids; the test watches nothing")
	}
	_ = fakes[0].Close() // Chrome crashes
	for i := 0; i < 50 && !m.conn().Closed(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	_, err := callTool(t, m.listPages, `{}`)
	var te *mcptool.Error
	if !errors.As(err, &te) || te.Code != toolerr.CodeBrowserRestarted || !te.Retryable ||
		!strings.Contains(te.Message, "snapshot uids") {
		t.Fatalf("the call after the crash: %v", err)
	}
	if len(fakes) != 2 || len(m.uids) != 0 || m.selected != "" {
		t.Errorf("connects %d, uids %d, selected %q: the old Chrome's state was kept", len(fakes), len(m.uids), m.selected)
	}
	out, err := callTool(t, m.listPages, `{}`)
	if err != nil {
		t.Fatalf("the call after the restart: %v", err)
	}
	if pages := out.(map[string]any)["pages"].([]pageEntry); len(pages) != 1 {
		t.Errorf("pages %v", pages)
	}
}

// The tools that take work_dir get it from _meta when the argument is left
// out (migration policy §2.4): a local page and a recording work with the
// directory named only in _meta (take_screenshot is above; upload_file goes
// through the same Manager.workDir).
func TestEveryWorkDirToolTakesItFromMeta(t *testing.T) {
	f := newFakeChrome(t, "about:blank")
	cl := tooltest.Open(t, testServer(newTestManager(t, Config{}, f)))
	dir := resolvedTempDir(t)
	if err := os.WriteFile(filepath.Join(dir, "p.html"), []byte("<p>x</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	meta := map[string]any{"jp.nlink/work_dir": dir}
	for _, c := range []struct{ tool, args string }{
		{"navigate_page", `{"url":` + quote("file://"+filepath.Join(dir, "p.html")) + `}`},
		{"screencast_start", `{}`},
	} {
		r, err := cl.CallTool(ctxT(t), c.tool, json.RawMessage(c.args), meta)
		if err != nil || r.IsError {
			var b struct{ Text string }
			if r != nil && len(r.Content) > 0 {
				_ = json.Unmarshal(r.Content[0], &b)
			}
			t.Errorf("%s with work_dir only in _meta: %v %s", c.tool, err, b.Text)
		}
	}
}

// fill_form looks every uid up before it fills anything: a stale uid late in
// the list leaves the form as it was.
func TestFillFormChecksEveryUIDFirst(t *testing.T) {
	f := newFakeChrome(t, "https://example.com/")
	m := newTestManager(t, Config{}, f)
	if _, err := callTool(t, m.takeSnapshot, `{}`); err != nil {
		t.Fatal(err)
	}
	var known string
	for uid := range m.uids {
		known = uid
		break
	}
	before := f.callCount("Runtime.callFunctionOn")
	_, err := callTool(t, m.fillForm, `{"elements":[{"uid":`+quote(known)+`,"value":"a"},{"uid":"9_9","value":"b"}]}`)
	if !isCode(err, toolerr.CodeElementNotFound) {
		t.Fatalf("a stale uid: %v", err)
	}
	if n := f.callCount("Runtime.callFunctionOn") - before; n != 0 {
		t.Errorf("%d fills ran before the stale uid was found", n)
	}
}
