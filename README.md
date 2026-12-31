# chrome-pilot-mcp

Design background: [RFP](docs/en/chrome-pilot-mcp-rfp.md) and the
[ADRs](docs/en/adr/).

[日本語](README.ja.md)

A Chrome automation MCP server with no third-party dependencies. It reimplements the core
automation surface of Google's
[chrome-devtools-mcp](https://github.com/ChromeDevTools/chrome-devtools-mcp)
as a single Go binary that speaks the Chrome DevTools Protocol (CDP)
directly — no npm, no npx, no puppeteer, and no third-party Go modules
either (the three modules it requires, nlink-jp/pathguard, nlink-jp/mcp and
nlink-jp/mcptool, are this organization's own and use only the standard
library).

## Why

Supply-chain risk. The upstream server runs via npx with a large transitive
npm dependency tree and downloads browser binaries at runtime. chrome-pilot-mcp
is built for environments where that is unacceptable:

- **Single static binary** — nothing is fetched at install or run time
- **No third-party Go modules** — `go.mod` requires only this
  organization's [nlink-jp/pathguard](https://github.com/nlink-jp/pathguard)
  (path safety), [nlink-jp/mcp](https://github.com/nlink-jp/mcp) (the MCP
  protocol) and [nlink-jp/mcptool](https://github.com/nlink-jp/mcptool) (the
  tool conventions), all standard library only; the WebSocket
  client (RFC 6455, localhost/plaintext only) is implemented in-house
- **Drives your installed Chrome** — launches it with a dedicated profile
  bound to `127.0.0.1`, or attaches to an existing debugging endpoint

## Tool surface (27 tools)

| Category | Tools |
|---|---|
| Pages (6) | `list_pages` / `new_page` / `select_page` / `close_page` / `navigate_page` / `wait_for` |
| Input (10) | `click` / `click_at` / `drag` / `fill` / `fill_form` / `hover` / `press_key` / `type_text` / `upload_file` / `handle_dialog` |
| Debugging (5) | `take_snapshot` / `take_screenshot` / `evaluate_script` / `list_console_messages` / `get_console_message` |
| Network (2) | `list_network_requests` / `get_network_request` |
| Emulation (2) | `emulate` / `resize_page` |
| Screencast (2) | `screencast_start` / `screencast_stop` (animated GIF) |

Notable behaviors:

- Element tools address elements by the `uid`s from `take_snapshot`
  (accessibility tree); each new snapshot invalidates previous uids.
  Elements that are clickable but carry no accessible name — icon-only
  buttons, empty click targets — are not in that tree, so they are
  recovered from the DOM and listed separately under it.
- When an action opens an `alert`/`confirm`/`prompt`, the page freezes
  until it is handled. The tool returns immediately with the dialog's
  type and message; call `handle_dialog` to continue. Acting on a page
  whose dialog is already open fails fast with `dialog_open` instead —
  the action never reached the page, and `details.blocked` names the CDP
  call that would have hung.
- A blocked page can still be inspected. `list_pages`,
  `list_console_messages`, `get_console_message`, `list_network_requests`
  and `get_network_request` read recorded state rather than the page
  itself, so they keep answering while a dialog holds the renderer — which
  is exactly when you want to know what the page logged.
- `wait_for` takes either `text` or a `selector` with a `state`
  (`visible`, `hidden`, `present`, `absent`).
- `list_console_messages` / `list_network_requests` return `lastMsgId` /
  `lastReqId`; pass them back as `sinceMsgId` / `sinceReqId` to fetch only
  what happened since.
- Snapshots report `checked` on checkboxes and radios, and `disabled=true`
  where it applies, so a toggle can be verified without a script.
- `emulate` sets the whole emulation state on every call: an omitted
  parameter is reset, so `emulate` with no arguments clears everything.
  `extraHttpHeaders` is the exception — it is only touched when provided,
  and takes a JSON object string like `{"X-Custom":"value"}`. After
  clearing `Offline`, Chrome reloads the error page by itself, so a URL
  that failed while offline can end up looking loaded.
- `screencast` frames only exist when the page repaints; a completely
  static page produces none. `screencast_stop` always reports `truncated`,
  and distinguishes `recordedMs` from the GIF's own `gifDurationMs`.
- `take_screenshot` saves under your `work_dir` and returns the image inline
  when small enough; `screencast_stop` writes an animated GIF assembled
  entirely with the Go standard library.
- Every file-producing tool takes a **required** absolute `work_dir` and
  writes under it. There is no default: an agent confined to a project and a
  session directory cannot open a file left in the server's temp directory,
  and a path it cannot open is not a result. The directory must already
  exist, and nothing here expands `~` or resolves a relative path. A
  `work_dir` naming a system location, your home directory itself, a
  credential or agent-control location, or **this server's own directory**
  (`config.toml` and the managed browser profiles: `~/Library/Application
  Support/chrome-pilot-mcp` on macOS, `~/.config/chrome-pilot-mcp` on Linux,
  `%AppData%\chrome-pilot-mcp` on Windows), a browser profile this server or
  another instance of it is using, or your own Chrome profile is refused with
  `work_dir_denied`, subdirectories included and whatever the spelling.
- A local file (`file://`, also inside `view-source:`) opens only under
  `work_dir`: `navigate_page` and `new_page` take `work_dir` for a local file
  (the argument, else the runtime's `_meta` hint; there is no default), and a
  credential or agent-control location under it is refused too. The tab may
  then load local files — its CSS and images, frames, a script's navigation —
  only from under the `work_dir`s it was opened with; anything else is blocked
  inside Chrome. A tab showing any other local file (one a script opened with
  `window.open`, or one you opened) can only be navigated away with
  `navigate_page`, and while it shows that file its console messages, network
  requests and dialog text are not returned. With `--attach`, a local file you
  open by hand in a tab this server has used is blocked the same way. A grant
  covers everything under `work_dir`, so name the narrowest directory.
- Nothing is written outside `work_dir`: a `filePath` given to
  `screencast_start` is relative to it, or absolute inside it, and anything
  else is refused with `path_not_allowed` before recording starts.
- `upload_file` takes `work_dir` too and hands the page only a file under it
  (relative to it, or absolute inside it) — a page can send what it is given
  anywhere, so copy the file into your work directory first. A path outside,
  a symlink leading out, a credential or agent-control file (`~/.ssh`, `.env`
  and the like) — and, since a page can send a file anywhere, a file named as a
  secret (`id_rsa`, `credentials.json`, `*service-account*.json`, `.env`) or
  whose path passes through a credential directory or file name (`.ssh`,
  `.aws`, `.config/gcloud`, `.npmrc`, `.netrc`, `.git-credentials`,
  `.bash_history`, `.docker/config.json` and the like) wherever it sits —
  anything in this server's own
  directory, in the profile of the Chrome it is driving or in your own Chrome
  profile, and a directory are refused before Chrome is asked for anything,
  under any spelling. The page is given the file's
  real path — for a symlink, its target, whose name the page sees — and the
  result's `uploaded` reports that path.
- Both refusals say why in `details.reason`: `outside_work_dir`
  (`path_not_allowed` only), `system_dir` and `home_dir` (`work_dir_denied`
  only), `sensitive_path` (a credential or agent-control location, or a
  `.env`; on upload also a secret's name, or a path through a credential
  directory or file name), `server_dir`, `browser_profile`,
  `unresolvable_path` (a NUL byte; on upload also a chain of links that does
  not end, or a path longer than any system opens), and `home_unknown` /
  `unconfigured` (the check could not be set up, so every call is refused).
- `drag` is mouse-event based; HTML5 dragstart/drop-based UIs are not
  simulated.
- Console and network capture starts when a page is first touched by a
  tool (domains are enabled on attach).

Tool names and argument schemas follow the upstream so agents can reuse
existing usage patterns. Lighthouse audits, performance insights, heap
snapshot analysis, extensions, and WebMCP are permanently out of scope.

## Install

Homebrew (macOS, Apple Silicon — signed & notarized prebuilt binary):

```sh
brew install nlink-jp/tap/chrome-pilot-mcp
```

Or grab a prebuilt binary for linux/amd64, linux/arm64, darwin/arm64, or
windows/amd64 from the
[releases page](https://github.com/nlink-jp/chrome-pilot-mcp/releases).

To build from source (Go 1.27.5+):

```sh
git clone https://github.com/nlink-jp/chrome-pilot-mcp
cd chrome-pilot-mcp
make build          # → dist/chrome-pilot-mcp
```

You also need Google Chrome installed — this server drives the browser you
already have and never downloads one.

## Build

```bash
make build    # → dist/chrome-pilot-mcp
make test     # go test ./...
```

## Usage

```bash
chrome-pilot-mcp --version   # print version
chrome-pilot-mcp             # serve MCP over stdio (used by MCP clients)
```

Flags:

| Flag | Meaning |
|---|---|
| `--headless` | Launch Chrome headless |
| `--channel <stable\|beta\|dev\|canary>` | Chrome channel to launch (default stable) |
| `--executable-path <path>` | Explicit Chrome binary (overrides `--channel`) |
| `--attach <ws://…\|port\|host:port>` | Attach to an existing debugging endpoint (loopback only) instead of launching |
| `--viewport <WxH>` | Initial viewport, e.g. `1280x800` |
| `--profile <name>` | Named persistent profile, kept across runs |
| `--user-data-dir <path>` | Explicit user-data-dir (exclusive with `--profile`) |
| `--allow-hosts <list>` | Comma-separated host allow list; setting any switches to default-deny |
| `--block-hosts <list>` | Comma-separated host block list; wins over the allow list |
| `--block-local` | Refuse every `file://` and `data:` URL (without it, `file://` opens only under the call's `work_dir`) |
| `--config <path>` | Config file to read (see below) |

Chrome is launched lazily on the first tool call, with the debugging port
bound to `127.0.0.1` on an ephemeral port. If that Chrome
goes away (exits, crashes, or is closed), the next call starts a new one and
answers `browser_restarted` (retryable): the old pages, snapshot uids, dialogs
and recordings are gone, so call `list_pages` and `take_snapshot` again. A call
during which Chrome goes away answers `browser_closed` (retryable).

The server speaks both eras of the MCP protocol: the 2026-07-28 revision
(clients that probe with `server/discover`) and the earlier `initialize`
handshake (2025-11-25, 2025-06-18, 2024-11-05), through the organization's
module [nlink-jp/mcp](https://github.com/nlink-jp/mcp). SIGINT and SIGTERM close
a launched Chrome and remove its throwaway profile before the server exits.
Requests piped in are all answered before the server exits at end of input.
([ADR-0009](docs/en/adr/0009-mcp-through-nlink-jp-mcp.md))

The tool conventions are the organization's module
[nlink-jp/mcptool](https://github.com/nlink-jp/mcptool): every tool refuses an
argument it does not declare (names match exactly, case included), a wrong
type, or a required argument left out, before it runs, and the error names
the argument in `details.argument` — `missing_argument` when it was left out,
`invalid_arguments` when it is empty or whitespace only.
([ADR-0010](docs/en/adr/0010-tool-conventions-through-mcptool.md))

## Configuration file

Everything above can also live in a TOML file — see
[config.example.toml](config.example.toml). `--config <path>` reads that
file (a missing file is a startup error); otherwise
`~/.config/chrome-pilot-mcp/config.toml` is used when present. The
working directory is **never** searched, so a config cannot be injected by
whatever directory the server happens to start in. Explicitly given flags
override the file.

```toml
[browser]
headless = true
profile  = "work"

[security]
allow_hosts = ["example.com", "*.example.com"]
```

## Browser profiles

By default each run gets a throwaway profile that is deleted on shutdown.
It is launched with a mock keychain, so it never reads the macOS login
keychain (where the key to your own Chrome's cookies lives) or asks for one;
a persistent profile keeps the real keychain.
`--profile <name>` keeps one under `profiles/<name>` in this server's own
directory (`~/Library/Application Support/chrome-pilot-mcp` on macOS,
`~/.config/chrome-pilot-mcp` on Linux, `%AppData%\chrome-pilot-mcp` on Windows;
mode 0700) so logins survive
across runs; `--user-data-dir <path>` uses a directory you name. Both are
refused together with `--attach`, and pointing `--user-data-dir` at your
real Chrome profile is refused outright — use `--attach` to drive a
browser you already have open.

A persistent profile accumulates cookies and logins. Treat that directory
as sensitive.

## Restricting where the browser can go

An agent driving this server can be prompt-injected, so destinations can
be limited from outside the agent's reach: the lists are fixed at startup
and no tool can change them.

```bash
chrome-pilot-mcp --allow-hosts "example.com,*.example.com"
```

Setting any `--allow-hosts` entry switches to default-deny.
`*.example.com` matches subdomains only, so list the apex separately if
you need it. `--block-hosts` wins over the allow list and works on its own
as a denylist.

Enforcement is two-layer: `navigate_page` / `new_page` refuse up front
with a `host_not_allowed` error, and a CDP interception fails every other
request — in-page `fetch`, redirects, subresources — with
`BlockedByClient`. Blocked requests still show up in
`list_network_requests`, so a blocked load is visible rather than
mysterious. With no lists configured the interception covers local files
only (`file://`, see above), so browsing the web pays nothing for it.
`view-source:` is judged by the URL inside it.

Known gaps (see [ADR-0001](docs/en/adr/0001-host-allow-block-lists.md)):
WebSocket connections are not intercepted, and pages the tool never
attached to are not covered. This is a guardrail against agent mishaps,
not a substitute for OS-level egress control.

MCP client configuration:

```json
{
  "mcpServers": {
    "chrome-pilot": {
      "command": "/path/to/chrome-pilot-mcp",
      "args": ["--headless"]
    }
  }
}
```

## Attribution

Tool names, schemas, and behavior are inspired by
[ChromeDevTools/chrome-devtools-mcp](https://github.com/ChromeDevTools/chrome-devtools-mcp)
(Google LLC, Apache-2.0). This project is an independent clean
reimplementation and contains no code from the upstream.

## License

MIT — see [LICENSE](LICENSE).
