package browser

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestBuildArgs(t *testing.T) {
	args := buildArgs("/tmp/profile", false, false)

	for _, want := range []string{
		"--remote-debugging-port=0",
		"--user-data-dir=/tmp/profile",
		"--no-first-run",
	} {
		if !slices.Contains(args, want) {
			t.Errorf("args missing %q: %v", want, args)
		}
	}
	if slices.Contains(args, "--headless=new") {
		t.Errorf("headless flag present without Headless option")
	}
	for _, a := range args {
		if strings.HasPrefix(a, "--remote-debugging-address") {
			t.Errorf("--remote-debugging-address must never be passed (loopback-only posture)")
		}
	}
	if args[len(args)-1] != "about:blank" {
		t.Errorf("last arg should be about:blank, got %q", args[len(args)-1])
	}

	headless := buildArgs("/tmp/profile", true, false)
	if !slices.Contains(headless, "--headless=new") {
		t.Errorf("headless args missing --headless=new: %v", headless)
	}
}

// A throwaway profile does not touch the user's keychain or keyring; a
// persistent one keeps the real store, where its logins live (ADR-0003).
func TestOnlyAThrowawayProfileUsesTheMockKeychain(t *testing.T) {
	store := []string{"--use-mock-keychain", "--password-store=basic"}
	throwaway := buildArgs("/tmp/profile", true, true)
	for _, want := range store {
		if !slices.Contains(throwaway, want) {
			t.Errorf("throwaway args missing %q: %v", want, throwaway)
		}
	}
	if throwaway[len(throwaway)-1] != "about:blank" {
		t.Errorf("last arg should be about:blank, got %q", throwaway[len(throwaway)-1])
	}
	persistent := buildArgs("/tmp/profile", true, false)
	for _, not := range store {
		if slices.Contains(persistent, not) {
			t.Errorf("a persistent profile is given %q: its logins would not survive", not)
		}
	}
}

func TestWSURLRegexp(t *testing.T) {
	line := "DevTools listening on ws://127.0.0.1:54321/devtools/browser/abc-def"
	m := wsURLRe.FindStringSubmatch(line)
	if m == nil || m[1] != "ws://127.0.0.1:54321/devtools/browser/abc-def" {
		t.Errorf("regexp failed on %q: %v", line, m)
	}
	if wsURLRe.MatchString("random stderr noise") {
		t.Errorf("regexp matched noise")
	}
}

func TestExecutableCandidates(t *testing.T) {
	tests := []struct {
		goos, channel string
		wantSubstr    string
	}{
		{"darwin", "stable", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"},
		{"darwin", "canary", "Google Chrome Canary"},
		{"linux", "stable", "google-chrome"},
		{"linux", "beta", "google-chrome-beta"},
	}
	for _, tt := range tests {
		got, err := executableCandidates(tt.goos, tt.channel)
		if err != nil {
			t.Errorf("%s/%s: %v", tt.goos, tt.channel, err)
			continue
		}
		found := false
		for _, c := range got {
			if strings.Contains(c, tt.wantSubstr) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s/%s: no candidate contains %q: %v", tt.goos, tt.channel, tt.wantSubstr, got)
		}
	}

	if _, err := executableCandidates("darwin", "nightly"); err == nil {
		t.Errorf("unknown channel should error")
	}
	if _, err := executableCandidates("plan9", "stable"); err == nil {
		t.Errorf("unsupported OS should error")
	}
}

func TestAttachRefusesNonLoopback(t *testing.T) {
	ctx := context.Background()
	for _, ep := range []string{
		"ws://192.168.1.10:9222/devtools/browser/x",
		"ws://evil.example.com:9222/devtools/browser/x",
		"192.168.1.10:9222",
	} {
		if _, err := Attach(ctx, ep); err == nil || !strings.Contains(err.Error(), "non-loopback") {
			t.Errorf("Attach(%q) should refuse non-loopback, got %v", ep, err)
		}
	}
}

func TestAttachWSURLDirect(t *testing.T) {
	b, err := Attach(context.Background(), "ws://127.0.0.1:9222/devtools/browser/abc")
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	if b.WSURL != "ws://127.0.0.1:9222/devtools/browser/abc" {
		t.Errorf("WSURL = %q", b.WSURL)
	}
	if b.Launched() {
		t.Errorf("attached browser must not report Launched")
	}
}

func TestAttachViaJSONVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json/version" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"Browser":"Chrome/140.0","webSocketDebuggerUrl":"ws://127.0.0.1:54321/devtools/browser/via-json"}`))
	}))
	defer srv.Close()

	hostPort := strings.TrimPrefix(srv.URL, "http://")
	b, err := Attach(context.Background(), hostPort)
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	if b.WSURL != "ws://127.0.0.1:54321/devtools/browser/via-json" {
		t.Errorf("WSURL = %q", b.WSURL)
	}
}

func TestAttachBadEndpoint(t *testing.T) {
	if _, err := Attach(context.Background(), "not an endpoint"); err == nil {
		t.Errorf("garbage endpoint should error")
	}
}

// fakeChrome is an executable that prints the DevTools line Chrome prints
// and then stays up, as Chrome does, appending a line to beat while it runs:
// a process that was killed stops beating, even before anyone reaps it.
func fakeChrome(t *testing.T) (exe, beat string) {
	t.Helper()
	dir := t.TempDir()
	exe, beat = filepath.Join(dir, "fake-chrome"), filepath.Join(dir, "beat")
	script := "#!/bin/sh\necho 'DevTools listening on ws://127.0.0.1:9/devtools/browser/x' >&2\n" +
		"while :; do echo . >> '" + beat + "'; sleep 0.05; done\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe, beat
}

func beats(t *testing.T, beat string) int {
	t.Helper()
	b, _ := os.ReadFile(beat)
	return len(b)
}

// A launched Chrome outlives the ctx of the call that launched it: the
// protocol layer cancels a call's ctx when the call returns, and Chrome must
// still be there for the next one. Close is what ends it.
func TestALaunchedChromeOutlivesTheLaunchingCtx(t *testing.T) {
	exe, beat := fakeChrome(t)
	ctx, cancel := context.WithCancel(context.Background())
	br, err := Launch(ctx, Options{ExecutablePath: exe})
	if err != nil {
		t.Fatal(err)
	}
	defer br.Close()
	cancel() // the launching call returns
	time.Sleep(200 * time.Millisecond)
	before := beats(t, beat)
	time.Sleep(400 * time.Millisecond)
	if after := beats(t, beat); after <= before {
		t.Fatalf("Chrome stopped with the launching call's ctx (%d beats, then %d)", before, after)
	}
}

// The wait for the endpoint is still bounded by the call's ctx, and a
// cancelled launch leaves no process behind.
func TestACancelledLaunchStopsWaitingAndKillsChrome(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "silent-chrome")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := Launch(ctx, Options{ExecutablePath: exe}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Launch = %v, want the ctx's error", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("a cancelled launch waited %s", time.Since(start))
	}
}

// Launch wires the profile's kind into the command line: the default,
// throwaway profile gets the mock keychain, an explicit --user-data-dir does
// not (ADR-0003).
func TestLaunchGivesOnlyAThrowawayProfileTheMockKeychain(t *testing.T) {
	for _, tc := range []struct {
		name     string
		opts     func(dir string) Options
		wantMock bool
	}{
		{"throwaway", func(string) Options { return Options{} }, true},
		{"user-data-dir", func(dir string) Options { return Options{UserDataDir: filepath.Join(dir, "profile")} }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			exe, argv := filepath.Join(dir, "fake-chrome"), filepath.Join(dir, "argv")
			script := "#!/bin/sh\nfor a in \"$@\"; do echo \"$a\" >> '" + argv + "'; done\n" +
				"echo 'DevTools listening on ws://127.0.0.1:9/devtools/browser/x' >&2\nexec sleep 30\n"
			if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			o := tc.opts(dir)
			o.ExecutablePath = exe
			br, err := Launch(context.Background(), o)
			if err != nil {
				t.Fatal(err)
			}
			defer br.Close()
			b, _ := os.ReadFile(argv)
			got := strings.Contains(string(b), "--use-mock-keychain\n")
			if got != tc.wantMock {
				t.Errorf("--use-mock-keychain passed = %v, want %v:\n%s", got, tc.wantMock, b)
			}
		})
	}
}

// Close asks a launched Chrome to stop with SIGTERM before the grace runs
// out: when the connection is what went away, Chrome still shuts down
// cleanly and writes its profile instead of being killed 10 s later.
func TestCloseSendsSIGTERMFirst(t *testing.T) {
	dir := t.TempDir()
	exe, mark := filepath.Join(dir, "fake-chrome"), filepath.Join(dir, "term")
	script := "#!/bin/sh\ntrap 'echo term > " + mark + "; exit 0' TERM\n" +
		"echo 'DevTools listening on ws://127.0.0.1:9/devtools/browser/x' >&2\nwhile :; do sleep 0.05; done\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	br, err := Launch(context.Background(), Options{ExecutablePath: exe})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	br.Close()
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("Close took %v: it waited for the kill", d)
	}
	if b, _ := os.ReadFile(mark); string(b) != "term\n" {
		t.Errorf("Chrome was not sent SIGTERM (mark %q)", b)
	}
}

// After a CDP Browser.close, CloseAsked lets Chrome finish on its own: a
// Chrome that exits within the grace is never sent SIGTERM on top of the
// shutdown it is doing.
func TestCloseAskedWaitsBeforeSIGTERM(t *testing.T) {
	dir := t.TempDir()
	exe, mark := filepath.Join(dir, "fake-chrome"), filepath.Join(dir, "term")
	script := "#!/bin/sh\ntrap 'echo term > " + mark + "; exit 0' TERM\n" +
		"echo 'DevTools listening on ws://127.0.0.1:9/devtools/browser/x' >&2\nsleep 0.4\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	br, err := Launch(context.Background(), Options{ExecutablePath: exe})
	if err != nil {
		t.Fatal(err)
	}
	br.CloseAsked()
	if b, err := os.ReadFile(mark); err == nil {
		t.Errorf("a Chrome closing on its own was sent SIGTERM (mark %q)", b)
	}
}

// One that does not finish within the grace gets SIGTERM, then the kill.
func TestCloseAskedSignalsAChromeThatDoesNotFinish(t *testing.T) {
	defer func(c, g time.Duration) { closeGrace, termGrace = c, g }(closeGrace, termGrace)
	closeGrace, termGrace = 200*time.Millisecond, 2*time.Second
	dir := t.TempDir()
	exe, mark := filepath.Join(dir, "fake-chrome"), filepath.Join(dir, "term")
	script := "#!/bin/sh\ntrap 'echo term > " + mark + "; exit 0' TERM\n" +
		"echo 'DevTools listening on ws://127.0.0.1:9/devtools/browser/x' >&2\nwhile :; do sleep 0.05; done\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	br, err := Launch(context.Background(), Options{ExecutablePath: exe})
	if err != nil {
		t.Fatal(err)
	}
	br.CloseAsked()
	if b, _ := os.ReadFile(mark); string(b) != "term\n" {
		t.Errorf("a Chrome that did not finish was not sent SIGTERM (mark %q)", b)
	}
}
