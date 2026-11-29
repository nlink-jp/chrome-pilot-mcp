package cmd

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nlink-jp/mcp"
	"github.com/nlink-jp/mcp/client"
	"github.com/nlink-jp/mcptool/serve"

	"github.com/nlink-jp/chrome-pilot-mcp/internal/tools"
)

// The shared homebrew formula template — used by every tool in the org — runs
// `<binary> --version` in its test block. Both spellings must work and must
// print the same string.
func TestVersionFlagAndSubcommandAgree(t *testing.T) {
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if code := Run(args, strings.NewReader(""), &out, io.Discard); code != 0 {
			t.Fatalf("%v: exit code %d", args, code)
		}
		return out.String()
	}

	flag := run("--version")
	sub := run("version")

	if want := Version + "\n"; flag != want {
		t.Errorf("--version printed %q, want %q", flag, want)
	}
	if flag != sub {
		t.Errorf("--version printed %q but `version` printed %q; they must agree", flag, sub)
	}
}

// serveOver runs Run with no arguments — the default serve — over pipes and
// opens it with nlink-jp/mcp's client, the way a dual-era MCP client does
// (server-migration §6). HOME is a fresh directory, so no developer config is
// read. Closing the client must end Run with 0. No browser is launched — the
// connection is lazy, so this runs without Chrome.
func serveOver(t *testing.T) *client.Client {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan int, 1)
	go func() { done <- Run(nil, inR, outW, io.Discard); _ = outW.Close() }()
	conn, err := client.NewLineConn(outR, inW, func() { _ = inW.Close() }, client.LineOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cl, err := client.Open(ctx, conn, client.Options{Client: mcp.Implementation{Name: "test", Version: "0"}})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		_ = cl.Close()
		select {
		case code := <-done:
			if code != 0 {
				t.Errorf("serve exit code %d", code)
			}
		case <-time.After(5 * time.Second):
			t.Error("serve did not end when stdin closed")
		}
		_ = outR.Close()
	})
	return cl
}

// TestServeListsTools drives the default serve path end-to-end over
// in-memory stdio: the server opens in the modern era with its identity, and
// tools/list includes the registered tools.
func TestServeListsTools(t *testing.T) {
	cl := serveOver(t)
	if cl.Era() != mcp.EraModern || cl.Server().Name != "chrome-pilot-mcp" {
		t.Errorf("era %v, server %+v", cl.Era(), cl.Server())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := cl.ListTools(ctx)
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	for _, tool := range []string{"list_pages", "new_page", "navigate_page", "take_snapshot", "take_screenshot", "evaluate_script", "wait_for"} {
		if !slices.ContainsFunc(list.Tools, func(tl client.Tool) bool { return tl.Name == tool }) {
			t.Errorf("tools/list missing %s", tool)
		}
	}
}

// TestServeSendsInstructions drives the served binary's entry point: what a
// client opens must carry tools.Instructions. mcptool's tests prove the
// field is carried when set; this one proves the binary sets it.
func TestServeSendsInstructions(t *testing.T) {
	if tools.Instructions == "" {
		t.Fatal("tools.Instructions is empty")
	}
	if got := serveOver(t).Instructions(); got != tools.Instructions {
		t.Errorf("instructions = %q, want tools.Instructions", got)
	}
}

// SIGINT and SIGTERM end the server through its ctx, even while stdin is
// open (server-migration §2), and both are the ones registered: mcptool's
// serve.Run then returns and the deferred Shutdown closes a launched Chrome
// (ADR-0010). Before the
// migration serve handled no signal, and SIGINT left Chrome and its
// throwaway profile behind.
func TestASignalEndsTheServer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	orig := serve.NotifyContext
	t.Cleanup(func() { serve.NotifyContext = orig })
	var registered []os.Signal
	serve.NotifyContext = func(parent context.Context, sigs ...os.Signal) (context.Context, context.CancelFunc) {
		registered = sigs
		ctx, cancel := context.WithCancel(parent)
		go func() { time.Sleep(100 * time.Millisecond); cancel() }() // the signal arrives
		return ctx, cancel
	}
	inR, inW := io.Pipe()
	defer func() { _ = inW.Close() }()
	done := make(chan int, 1)
	go func() { done <- Run(nil, inR, io.Discard, io.Discard) }()
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("serve exit code %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the server did not end on the signal")
	}
	for _, want := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		if !slices.Contains(registered, want) {
			t.Errorf("%v is not among the signals that end the server: %v", want, registered)
		}
	}
}

// TestFlagsOverrideConfig pins the ADR-0002 precedence: an explicitly
// given flag wins, while an unset flag must not clobber the file value
// with its zero value.
func TestFlagsOverrideConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := `
[browser]
headless = true
channel  = "beta"
viewport = "800x600"
profile  = "work"

[security]
allow_hosts = ["example.com"]
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := buildConfig([]string{"--config", path, "--channel", "dev", "--allow-hosts", "other.test,*.other.test"})
	if err != nil {
		t.Fatalf("buildConfig: %v", err)
	}

	// Overridden by flags.
	if cfg.Channel != "dev" {
		t.Errorf("channel = %q, want the flag value dev", cfg.Channel)
	}
	if !slices.Equal(cfg.AllowHosts, []string{"other.test", "*.other.test"}) {
		t.Errorf("allow_hosts = %v, want the flag list", cfg.AllowHosts)
	}
	// Untouched by flags → file values survive.
	if !cfg.Headless {
		t.Errorf("headless from config was lost")
	}
	if cfg.ViewportWidth != 800 || cfg.ViewportHeight != 600 {
		t.Errorf("viewport = %dx%d, want 800x600 from config", cfg.ViewportWidth, cfg.ViewportHeight)
	}
	if cfg.Profile != "work" {
		t.Errorf("profile = %q, want work from config", cfg.Profile)
	}
}

func TestMissingExplicitConfigIsError(t *testing.T) {
	_, err := buildConfig([]string{"--config", filepath.Join(t.TempDir(), "nope.toml")})
	if err == nil {
		t.Errorf("explicit --config with a missing file must fail")
	}
}

func TestConflictingProfileOptions(t *testing.T) {
	tests := [][]string{
		{"--profile", "work", "--user-data-dir", "/tmp/x"},
		{"--attach", "9222", "--profile", "work"},
		{"--attach", "9222", "--user-data-dir", "/tmp/x"},
	}
	for _, args := range tests {
		if _, err := buildConfig(args); err == nil {
			t.Errorf("%v should be rejected", args)
		}
	}
}

func TestSplitList(t *testing.T) {
	if got := splitList("a.test, b.test ,,c.test"); !slices.Equal(got, []string{"a.test", "b.test", "c.test"}) {
		t.Errorf("splitList = %v", got)
	}
	if got := splitList("  "); len(got) != 0 {
		t.Errorf("blank list = %v, want empty", got)
	}
}

func TestParseViewport(t *testing.T) {
	w, h, err := parseViewport("1280x800")
	if err != nil || w != 1280 || h != 800 {
		t.Errorf("parseViewport(1280x800) = %d,%d,%v", w, h, err)
	}
	for _, bad := range []string{"1280", "x", "0x100", "-1x5", "axb"} {
		if _, _, err := parseViewport(bad); err == nil {
			t.Errorf("parseViewport(%q) should fail", bad)
		}
	}
}

// TestUnknownFlagFails pins the exit code contract: a bad flag must not fall
// through into serve (which would block on stdin).
func TestUnknownFlagFails(t *testing.T) {
	var errBuf bytes.Buffer
	if code := Run([]string{"--no-such-flag"}, strings.NewReader(""), io.Discard, &errBuf); code != 2 {
		t.Errorf("unknown flag: exit code %d, want 2 (stderr: %s)", code, errBuf.String())
	}
}
