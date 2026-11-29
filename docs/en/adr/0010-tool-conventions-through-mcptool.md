# ADR-0010: The tool conventions come from nlink-jp/mcptool

| Field | Value |
|-------|-------|
| Status | **Accepted** (2026-11-29) |
| Date | 2026-11-29 |
| Binds | chrome-pilot-mcp |
| Decision makers | nlink-jp maintainers |
| Triggered by | Organization ADR-031 (the MCP tool conventions live in one module, and servers stop copying them); issue nlink-jp/chrome-pilot-mcp#2 |

> The Japanese text (`docs/ja/adr/0010-tool-conventions-through-mcptool.ja.md`) is the source; this is its translation.

## Context

ADR-0009 moved the protocol layer onto nlink-jp/mcp. The conventions above it stayed as copied from data-toolbox-mcp:

- `internal/mcpserver` (`New`, `RegisterTool`, `Tool`, `RawResult`, `RequestMeta`, the mapping of results and errors)
- `internal/transport` (the holder of the streams)
- `internal/workdir` (`NewResolverFor(places…)`: the layer that carries pathguard's judgement and `_meta` onto `toolerr` errors)
- each handler's `decodeArgs` (encoding/json decoding)
- `internal/toolerr`'s `Error` type (`New`, `Newf`, `WithDetails`, `Is`)
- the start-up hook (`notifyContext`)

chrome-pilot-mcp is family C, with no job manager. Five tools take work_dir: `take_screenshot`, `screencast_start` and `upload_file` require it; `navigate_page` and `new_page` take it only for a local file.

## Decision

Follow mcptool's migration policy (`docs/en/migration.md`, up to v0.1.6). The items that apply here:

1. **Registering the tools (policy §2.1)**:
   - The descriptors become `mcptool.Tool`. `tools.RegisterAll(ms, m)` registers the 27 tools in order with `mcptool.Add` and `AddNoArgs`, and returns an error.
   - `list_pages`, `take_snapshot` and `screencast_stop`, which take no arguments, use `AddNoArgs`.
   - `closed()` adds the top-level `additionalProperties:false` in one place, so a tool added later cannot forget it. Nested objects keep what they declare.
   - `internal/mcpserver` and `internal/transport` go.
2. **The error type (policy §1)**: `internal/toolerr` becomes the code constants only. `CodeInvalidArguments` and `CodeMissingArgument` name mcptool's constants. Errors are built with `mcptool.NewError`, `Errorf`, `With` and `WithDetails`.
3. **Handlers and errors (policy §2.2)**: a handler receives its decoded argument struct. `mapErr`, which maps lower-layer errors, stays in one place (`wrap`, `wrap0`), unchanged. The argument checks use the two helpers in `args.go`.

   | Case | Now | From here | details |
   |---|---|---|---|
   | A required argument left out (or `null`) | the handler's `missing_argument` ("uid is required" and the like) | mcptool's `missing_argument` (`missing required argument "uid"`) | `argument: <name>` |
   | A required string that is empty | `missing_argument` | `invalid_arguments` (still "uid is required") | `argument: <name>` |
   | A required string that is whitespace only | passed (Chrome found no element, and the like) | `invalid_arguments` (as empty) | `argument: <name>` |
   | The two arguments of `drag` and `upload_file` | one message named both | each is named on its own | `argument: <name>` |
   | `resize_page` width or height 0 or below | `invalid_arguments` (both in one message) | `invalid_arguments` ("width must be a positive integer") | `argument: <name>` |
   | `fill_form` with an empty `elements` | `missing_argument` | `invalid_arguments` | `argument: "elements"` |
   | A `fill_form` element whose `uid` is empty or whitespace | Chrome found no element | `invalid_arguments` ("elements[0].uid is required") | `argument: "elements"` |
   | A `fill_form` element with `value` left out (or `null`) | the field was silently cleared | `invalid_arguments` ("elements[0].value is required ("" clears the field)") | `argument: "elements"` |
   | `wait_for` with neither `text` nor `selector` | `missing_argument` | `missing_argument` (message unchanged) | `one_of: ["text","selector"]` |
   | `wait_for` with both | `invalid_arguments` | `invalid_arguments` (message unchanged) | `one_of: ["text","selector"]` |
   | `wait_for` with a whitespace-only `selector` | a syntax error in the page | `invalid_arguments` | `argument: "selector"` |
   | A bad value (`action`, `key`, `submitKey`, `format`, `colorScheme`, `networkConditions`, `geolocation`, `viewport`, `extraHttpHeaders`, `state`, `filePath`, an evicted `msgid` or `reqid`) | `invalid_arguments` (no details) | `invalid_arguments` (message unchanged) | `argument: <name>` |
   | `resize_page` width or height not an integer | the schema said number, the field read an integer ("must be a number" contradicted itself) | the schema says integer | `argument: <name>` |
   | `screencast_start` again on a page that is recording | `invalid_arguments` | `screencast_active` (a state error) | none |
   | An unknown name, a name in another case, a wrong type | `invalid_arguments` (encoding/json's wording; a name in another case passed) | `invalid_arguments` (mcptool's `unknown argument "…"`, `argument "…" must be …`) | `argument: <name>` |

   `fill`'s `value` and `type_text`'s `text` take the empty string as a value (clear the field, type nothing). Only leaving them out is refused.

   `emulate` and `type_text` check every argument before applying anything (see "Defects found").
4. **work_dir (policy §2.4)**:
   - The resolver becomes `mcptool/workdir.New(pgwd.Options{Protected: m.protectedPlaces(), RequiredHint: …})`.
   - `RequiredHint` keeps today's sentence ("Results come back as paths, and a path you cannot open is worth nothing."). Not one character of `work_dir_required`'s message changes.
   - The work directory still comes from `Manager.workDir`, through `Resolve(ctx, args.WorkDir)`. A tool whose schema requires `work_dir` does not turn away a call that names it only in `_meta` (mcptool v0.1.5 or later).
   - `LocalPath` and `OutboundPath`'s `(reason, why)` feed `details.reason` as they are.
   - `internal/workdir` goes.
5. **Serving (policy §2.3)**:
   - `serve` builds the server in `newServer` with `mcptool.New`, registers with `RegisterAll` and runs it with `serve.Run`. The streams are the stdin and stdout `Run` was handed; the log is the stderr slog, passed in `mcptool.Options{Logger}` and `serve.Options{Logger}`.
   - mcptool's defaults (`Workers` 1, `QueueDepth` 256) are ADR-0009's values. The instructions are sent as before.
   - `Manager.Shutdown`, which closes Chrome and removes its throwaway profile, still runs in a defer after `serve.Run` returns. SIGINT and SIGTERM are `serve.Run`'s.
   - The local `serve` function becomes `serveMCP`, since the package name is taken.
6. **Tests (policy §5)**:
   - The tests that call a handler directly use a `callTool` that decodes the arguments strictly into its struct (an unknown name fails) and goes through `wrap`. A block result is read through mcptool, served by a throwaway tool (`blocksOf`).
   - The contract tests run over the real `tools/list` answer (`registeredTools`).
   - `tooltest.ProbeMatrix` and `tooltest.SchemaContract` run against the real tool table.
   - Every tool refuses an unknown name and a name in another case, by name, with nothing reaching Chrome.
   - The 32 refusals made before Chrome is asked are compared whole (code, message, details).
   - The work_dir path: a call naming it only in `_meta` works there, the argument wins over `_meta`, and with neither the `work_dir_required` message is compared character for character.
   - So is that results arrive with `<`, `>` and `&` unescaped, that `serve` sets no `Workers` or `QueueDepth` (AST), and that mcptool's warnings reach stderr.
   - Before and after are compared with `mcpsnap` v0.1.6 (before: v0.11.0; after: the `dist/` binary; both with HOME cut off). `list_pages` is not called (it launches Chrome). Every one of the 98 calls sent is refused while its arguments are read, and Chrome is never launched.
7. **Dependency**: add `github.com/nlink-jp/mcptool` v0.1.6 (the floor for a server that takes work_dir is v0.1.5; policy §2.4). `github.com/nlink-jp/mcp` becomes v0.4.0 (mcptool requires it). As the dependency rule says, both are nlink-jp modules written on the standard library only.
8. **Version**: a minor bump (v0.12.0).

## What changes outside (from mcptool's detailed design §5.1)

- Argument errors carry `details.argument`. A required argument left out is `missing_argument`; an empty or whitespace-only one is `invalid_arguments` (the table in 3).
- A name in another case is refused. The 27 schemas set `additionalProperties:false` at the top level.
- `<`, `>` and `&` arrive unescaped: as they are, not as `\u003c`, `\u003e`, `\u0026`. The values are the same. This touches results (page URLs and titles, snapshots, console text and the like) and error texts.
- A result that cannot be encoded is an `internal_error` result instead of a JSON-RPC error; an error with no code is `internal_error` JSON instead of plain text.
- With several problems in one call, the first one reported may change (unknown → missing → type).

The differences `mcpsnap` showed are the argument errors' `details.argument` and the schemas' `additionalProperties:false`, and nothing else. The instructions and the tools' order and descriptions are unchanged.

These changes are one commit: all of them follow from replacing the shell with mcptool and none can be had apart from the others.

## Defects found (closed by the migration)

- Arguments were decoded with encoding/json, so a name in another case (`URL`, `Work_dir`, …) was taken as the declared one. mcptool tells them apart and refuses it.
- The schemas were not closed (no top-level `additionalProperties:false`), so to a client that validates arguments a typo looked fine. `closed()` closes every tool's.
- `list_pages` did not read its arguments and accepted unknown names. With `AddNoArgs`, mcptool refuses them.
- A required string of whitespace only passed the check and reached Chrome. It is refused as empty.
- An error with no code came back as plain text, and a result that could not be encoded as a JSON-RPC error. Both are `internal_error`.

Found by the independent verification of this migration (present since v0.11.0, fixed in the same release):

- **After the Chrome being driven exited, crashed or was closed, every call failed with "cdp: connection closed" until the server restarted.** The next call starts a new Chrome (or attaches again), forgets the old pages, uids, dialogs, file grants and recordings, and answers `browser_restarted`, retryable. The call that finds it does not succeed, so pages and uids the caller knew of are never silently taken to mean something else. The connection is an atomic pointer (frame acks, the Fetch guard and a recording's timer read it outside m.mu). The operator chose to include this in this release. The second verification found more, fixed with it:
  - A relaunch that failed once let the next call go ahead on the new Chrome without `browser_restarted`. Dropping the old one sets a pending report, cleared only once `browser_restarted` has been answered.
  - While there was no connection (after a failed relaunch, say), a background goroutine could call a nil connection and panic. With none, `conn` returns a closed client that answers every call `cdp.ErrClosed`.
  - A call during which Chrome went away was `internal_error` "cdp: connection closed". It is `browser_closed`, retryable. `handle_dialog`, `get_console_message` and `get_network_request`, which read only records, notice the crash and relaunch too (and do not launch a Chrome that was never started).
  - When only the connection was lost and Chrome was still running, it was killed after 10 s (a persistent profile would lose what it was writing). Since it cannot be asked over CDP then, it is sent SIGTERM first and given the grace to shut down cleanly before the kill. When the server shuts down after sending CDP `Browser.close`, no signal is laid on top of that shutdown: it is given the grace, then SIGTERM, then the kill (from the third check).
  - A failed write (before the read loop notices the drop) is also the connection gone, answered `browser_closed`.
  - The crashed Chrome's console messages and network requests are kept across the relaunch and stay readable by id (often the clue to why it went); only the index of Chrome's own request ids, which the new Chrome reuses, is dropped.
  - A failed re-attach was `browser_launch_failed` although nothing was launched. It is `attach_failed`, and the report says the server attached again.
- `emulate` checked a later argument only after applying the earlier ones (a bad `viewport` after `colorScheme: "dark"` was refused with the page left dark), and `type_text` refused a bad `submitKey` after typing the text. Both check every argument before applying anything.
- A `fill_form` element with `value` left out silently cleared the field (mcptool does not check nested required). It is refused. `fill_form` looks every uid up before it fills anything (a stale uid late in the list was found with the form half filled).
- `resize_page`'s schema said number while it read an integer, refusing `1.5` as "must be a number". It says integer.
- Many value errors had no `details.argument`. All have it (`wait_for`'s errors about `text` and `selector` together carry `details.one_of` instead, as they name no single argument).
- A second `screencast_start` on a recording page was `invalid_arguments`. It is a state error: `screencast_active`.

## Consequences

- `internal/tools` keeps only the tools, their checks, the Chrome driving and the rules for where work_dir may point (`protectedPlaces`, `confine.go`); `internal/toolerr` only the code constants.
- A defect in the conventions is fixed once in mcptool and arrives when the floor is raised.

## Alternatives considered

| Option | Why not |
|---|---|
| Keep `internal/mcpserver` as a thin layer over mcptool | It keeps a copy, against ADR-031's purpose; the registrations can already be written in mcptool's shape |
| Keep the empty string as `missing_argument` | Left out (mcptool's `missing_argument`) and written but empty (a bad value) would be told apart differently from the rest of the family |
| Leave the `fill_form` element `uid` check to mcptool's schema check | mcptool does not check nested schemas (outside its design); an empty `uid` would be found missing only once it reached Chrome |

## References

- Organization ADR-031 (the conventions layer in one module)
- nlink-jp/mcptool v0.1.6: `docs/en/migration.md`, `docs/en/design.md` §5.1
- ADR-0009 (protocol layer), ADR-0007 (pathguard), ADR-0005 (the work_dir contract)
