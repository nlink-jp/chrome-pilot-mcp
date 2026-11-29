# ADR-0009: The MCP protocol layer becomes nlink-jp/mcp — both eras

| Field | Value |
|-------|-------|
| Status | **Accepted** (2026-11-28) |
| Date | 2026-11-28 |
| Binds | chrome-pilot-mcp |
| Decision makers | nlink-jp maintainers |
| Triggered by | Organization ADR-030 (every MCP implementation speaks both eras and takes its protocol layer only from nlink-jp/mcp); issue nlink-jp/chrome-pilot-mcp#1 |

## Context

`internal/mcpserver`, `internal/transport` and `internal/jsonrpc` were a hand-written stdio MCP server, fixed at
2024-11-05 and speaking the legacy era only (the `initialize` handshake), so a modern-only client of the 2026-07-28
revision could not reach it. chrome-pilot-mcp belongs to family C (mcpserver; nlink-jp/mcp's server-migration §1),
whose reference implementation is data-toolbox-mcp (its ADR-0013). The re-measurement of the real peers (2026-11-27,
ADR-030 §7) is recorded in asn-lookup's ADR-0001: Claude Code 2.1.311, gem-agent and lagent are all dual-era.

## Decision

Follow the common policy (nlink-jp/mcp's `docs/en/server-migration.md`, v0.3.0), with these items for this
repository:

1. **The shape seen from outside stays (policy §2).** *(Replaced by ADR-0010, 2026-11-29: `internal/mcpserver` and `internal/transport` are gone; the tools register on nlink-jp/mcptool.)* `mcpserver.New(name, version, transport, logger)`,
   `RegisterTool`, `Tools`, `SetInstructions`, `RequestMeta`, `WithRequestMeta`, `RawResult` and `ContentBlock` stay;
   nothing is added. `Serve(ctx)` calls `AddTool` in registration order, then `ToolServer.Serve`. A handler's value
   becomes the same content as before (`take_screenshot`'s image block included); `req.Meta` goes into the ctx.
2. **Transport (policy §2)**: `transport.NewStdioTransport(in, out)` stays as the holder of the two streams (`In`,
   `Out`); its 1 MiB `bufio.Scanner` and read/write code go. `internal/jsonrpc` goes.
3. **Options (policy §2)**: `Workers` 1 (calls were served one at a time, and the page state assumes it),
   `QueueDepth` 256; the logger is the one `cmd` builds on stderr.
4. **Behaviour that changes (policy §4)**:
   - An unknown tool is -32602 instead of -32601; `ping` gets `{}` instead of -32601.
   - `tools/*` before initialize is -32602, and so are `arguments` that is not an object.
   - A request with `"id":null` gets -32600 (it was silent, as a notification).
   - The line cap goes from 1 MiB to 16 MiB; a line over it gets -32600 and reading goes on (it stopped). A blank line
     is no longer answered (it got -32700).
   - A failed write to stdout stops the server (it was logged and reading went on).
   - A panic in a tool is answered -32603 and the server goes on (it ended the process, Chrome left running).
   - The version moves from a fixed 2024-11-05 to legacy negotiation and the modern era.
5. **Signals (policy §2)**: SIGINT and SIGTERM cancel the server's ctx (`signal.NotifyContext`), even mid-read;
   `Serve` returns within the module's shutdown grace (5 s) and the deferred `Manager.Shutdown` runs (see the
   defects).
6. **Cancellation (policy §5)**: `notifications/cancelled` cancels the call's ctx, which ends the CDP call in flight;
   the module sends no answer for the cancelled call. What outlives a call keeps its own lifetime: the launched Chrome
   (see the defects), the screencast's frame acknowledgements and the request guard's decisions, which already ran
   on their own bounded contexts. A CDP call writes its message before it waits for the answer, so a cancelled call
   still reaches Chrome; only the wait is abandoned. `screencast_start` whose call fails — cancelled, or past its
   time limit — has therefore written the start, so it now stops the timer and sends `Page.stopScreencast` apart
   from the cancellation: with the state gone, nothing would collect the frames and no tool could stop it (a test
   fails without this). `screencast_stop` waits for its stop's answer apart from the cancellation too, and it and
   `take_screenshot` check the ctx before writing their file, so a cancelled call writes none. Those two tests pin
   the outcome; the windows the checks close — after the state is taken, after the capture returns — are too short
   to aim a test at, and the tests pass before the change too.
7. **Dependency**: `github.com/nlink-jp/mcp` is added — an nlink-jp module, standard library only, as the dependency
   rule requires.
8. **Version**: minor (v0.11.0).

## Defects found (fixed in their own fix commit)

- **Chrome would have been killed when the call that launched it returned.** `browser.Launch` started Chrome with
  `exec.CommandContext(ctx)` on the call's ctx. The old layer handed every handler the server's never-cancelled
  ctx, so nothing showed; the module cancels each call's ctx when the call returns, so the first call would have
  killed Chrome and the second found it gone. Chrome now starts with `exec.Command`; ctx bounds only the wait for
  the DevTools endpoint (a cancelled launch still kills what it started), and `Browser.Close` is the end. A test
  with a fake Chrome that beats while it runs fails without the fix; a real headless Chrome answered a second call
  after the fix.
- **SIGINT and SIGTERM left a launched Chrome and its throwaway profile behind.** `serve` handled no signal, so a
  signal ended the process before the deferred `Manager.Shutdown` could close Chrome and remove the profile. With
  the signal context `Serve` returns and Shutdown runs; measured with real headless Chrome, a SIGINT left no Chrome
  process and no profile directory.
- **A start could slip in while a recording was being stopped.** `screencast_stop` and a failed `screencast_start`
  removed the recording's state before they sent `Page.stopScreencast`, so a new start on the page could pass the
  "already recording" check in between and be halted by that stop. The state now stays registered, marked
  stopping, until the stop is sent; a start in the meantime is refused (a test fails without this).

## Consequences

- Modern-only clients reach it too; legacy clients are answered as before.
- Tests run through the module's `client` (`internal/mcpserver`, `cmd`; since ADR-0010, mcptool's `tooltest`); a test against the three probe clients and
  a signal test were added. Unit tests still never touch Chrome; the manual end-to-end check with `--headless`
  stays as AGENTS.md describes it.

## Alternatives considered

| Alternative | Why not |
|---|---|
| Drop `mcpserver` and register the tools on the module directly | Every tool's and test's registration would change; the thin layer leaves the tools unchanged (ADR-0010 later did this, on nlink-jp/mcptool) |
| Launch Chrome under a server-lifetime ctx passed into the Manager | A cancelled server would SIGKILL Chrome before Shutdown asks it to close; `Browser.Close` already owns the end |

## References

- Organization ADR-030, ADR-025
- nlink-jp/mcp v0.3.0: `docs/en/server-migration.md`
- data-toolbox-mcp ADR-0013 (family C's reference implementation)
- asn-lookup ADR-0001 (the re-measured peers)
- Issue nlink-jp/chrome-pilot-mcp#1
