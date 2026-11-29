# ADR-0009: MCP のプロトコル層を nlink-jp/mcp にする — 新旧両方の時代を話す

| 項目 | 値 |
|-------|-----|
| Status | **Accepted**（2026-11-28） |
| Date | 2026-11-28 |
| Binds | chrome-pilot-mcp |
| Decision makers | nlink-jp maintainers |
| Triggered by | 組織 ADR-030（MCP の実装は新旧両方の時代を話し、プロトコル層は nlink-jp/mcp だけから取る）。issue nlink-jp/chrome-pilot-mcp#1 |

## Context

`internal/mcpserver`・`internal/transport`・`internal/jsonrpc` は、手書きの stdio MCP サーバだった。版は固定の
2024-11-05 で、旧方式（`initialize` の握手）だけを話す。そのため、2026-07-28 版の新方式専用のクライアントからは
つながらない。chrome-pilot-mcp は家系 C（mcpserver。nlink-jp/mcp の文書 server-migration §1）に属し、その参照実装は
data-toolbox-mcp（同リポの ADR-0013）である。実際の相手の測り直し（2026-11-27、ADR-030 §7）は asn-lookup の
ADR-0001 にある。Claude Code 2.1.311・gem-agent・lagent は、どれも両対応だった。

## Decision

共通の方針（nlink-jp/mcp の `docs/ja/server-migration.ja.md`、v0.3.0）に従う。このリポに当てはまる項目は次のとおり。

1. **外から見える形は変えない（方針 §2）。** *（ADR-0010 で置き換えた、2026-11-29: `internal/mcpserver`・`internal/transport` は消え、ツールは nlink-jp/mcptool に登録する。）* `mcpserver.New(name, version, transport, logger)`・`RegisterTool`・
   `Tools`・`SetInstructions`・`RequestMeta`・`WithRequestMeta`・`RawResult`・`ContentBlock` を残し、足すものは
   無い。`Serve(ctx)` は、登録順に `AddTool` してから `ToolServer.Serve` を呼ぶ。ハンドラの値は、これまでと同じ形の
   結果に写す（`take_screenshot` の画像の block も含む）。`req.Meta` は ctx に載せる。
2. **transport（方針 §2）**: `transport.NewStdioTransport(in, out)` は、入出力の入れ物として残す（`In`・`Out`）。
   1 MiB の `bufio.Scanner` と、読み書きの処理は消す。`internal/jsonrpc` は消す。
3. **選択肢（方針 §2）**: `Workers` は 1（呼び出しは 1 つずつ処理していた。ページの状態もそれを前提にしている）、
   `QueueDepth` は 256。ログは、`cmd` が stderr に作る slog をそのまま渡す。
4. **変わる振る舞い（方針 §4）**:
   - 未知のツールは -32601 から -32602 になる。`ping` には -32601 ではなく `{}` を返す。
   - initialize の前の `tools/*` は -32602 になる。オブジェクトでない `arguments` も -32602 になる。
   - `"id":null` の要求は -32600 になる（これまでは通知として黙っていた）。
   - 1 行の上限は 1 MiB から 16 MiB になる。上限を超えた行は -32600 を返して読み続ける（これまでは止まった）。
     空行には答えなくなる（これまでは -32700）。
   - stdout への書き込みの失敗で止まる（これまではログに出して読み続けた）。
   - ツールの panic には -32603 を返し、サーバは動き続ける（これまではプロセスが終わり、Chrome が残った）。
   - 版は 2024-11-05 固定から、旧方式の交渉と新方式に変わる。
5. **信号（方針 §2）**: SIGINT・SIGTERM で、読み取りの途中でもサーバの ctx が取り消される（`signal.NotifyContext`）。
   `Serve` はモジュールのシャットダウンの猶予（5 秒）のうちに戻り、後回しにした `Manager.Shutdown` が走る（下の
   不具合を参照）。
6. **取り消し（方針 §5）**: `notifications/cancelled` で呼び出しの ctx が取り消され、送っている途中の CDP の呼び出しが
   終わる。モジュールは、取り消された呼び出しには答えない。呼び出しより長く生きるものは、それ自身の寿命を保つ。起動した
   Chrome（下の不具合を参照）、画面録画のフレームの受領、要求の見張りの判定がそれで、後の 2 つは、もとから上限つきの
   自分の ctx で動いていた。CDP の呼び出しは、答えを待つ前に言付けを書くので、取り消された呼び出しも
   Chrome には届く。捨てるのは待つことだけである。そのため、呼び出しが失敗した（取り消された、または上限時間を過ぎた）
   `screencast_start` は、開始をすでに送っている。いまは、タイマーを止め、取り消しから切り離して `Page.stopScreencast` を
   送る。状態が消えると、フレームを集めるものも、録画を止めるツールも無くなるからである（直す前に落ちる試験つき）。
   `screencast_stop` も、停止の答えを取り消しから切り離して待つ。それと `take_screenshot` は、ファイルを書く前に ctx を
   確かめるので、取り消された呼び出しは何も書かない。この 2 つの試験は結果を押さえる。これらの確かめが塞ぐ隙間（状態を
   取り出した後、取り込みが戻った後）は短すぎて試験で狙えず、試験は変更の前でも通る。
7. **依存**: `github.com/nlink-jp/mcp` を足す。依存の決まりのとおり、標準ライブラリだけで書かれた nlink-jp の
   モジュールである。
8. **版**: minor を上げる（v0.11.0）。

## 見つけた不具合（別の fix コミットで直した）

- **Chrome が、それを起動した呼び出しが戻るときに殺されるところだった。** `browser.Launch` は、呼び出しの ctx で
  `exec.CommandContext(ctx)` を使って Chrome を起動していた。旧の層はどのハンドラにも、取り消されることの無い
  サーバの ctx を渡していたので、表には出なかった。モジュールは、呼び出しが戻るたびにその ctx を取り消す。そのため、
  最初の呼び出しが Chrome を殺し、2 回目の呼び出しは Chrome がいない状態になるところだった。いまは `exec.Command` で
  起動する。ctx が押さえるのは DevTools の接続先を待つ間だけで（取り消された起動は、起こしたものを殺す）、終わりは
  `Browser.Close` が決める。動いている間だけ印を書く偽の Chrome で、直す前に落ちる試験を足した。直した後、実際の
  ヘッドレスの Chrome が 2 回目の呼び出しに答えた。
- **SIGINT・SIGTERM で、起動した Chrome と使い捨てのプロファイルが残っていた。** `serve` は信号を扱っておらず、信号で
  プロセスが終わり、後回しにした `Manager.Shutdown` が Chrome を閉じてプロファイルを消す前に終わっていた。信号の ctx を
  使えば `Serve` が戻り、Shutdown が走る。実際のヘッドレスの Chrome で測ると、SIGINT の後に Chrome のプロセスも
  プロファイルの階層も残らなかった。
- **録画を止めている間に、新しい開始が割り込めた。** `screencast_stop` と、失敗した `screencast_start` は、
  `Page.stopScreencast` を送る前に録画の状態を消していた。そのため、その間にページで新しい開始が「録画中」の判定を
  すり抜け、その停止で止められることがあった。いまは、停止を送り終えるまで状態を「止めている途中」として残し、その間の開始を
  断る（直す前に落ちる試験つき）。

## Consequences

- 新方式専用のクライアントからもつながる。旧方式のクライアントには、これまでどおり答える。
- 試験はモジュールの `client` で動かす（`internal/mcpserver`・`cmd`。ADR-0010 からは mcptool の `tooltest`）。探りのクライアント 3 種の組み合わせと、信号の
  試験を足した。単体試験は、これまでどおり Chrome に触れない。`--headless` での手での通しの確かめは、AGENTS.md の
  とおりに残る。

## Alternatives considered

| 案 | 採らない理由 |
|---|---|
| `mcpserver` を消し、ツールを直接モジュールに登録する | ツールと試験の登録の形がすべて変わる。薄い層を残せば、ツールは変わらない（後に ADR-0010 が nlink-jp/mcptool の上でそうした） |
| Manager にサーバの寿命の ctx を渡して、その下で Chrome を起動する | サーバの取り消しで、Shutdown が閉じるよう頼む前に Chrome が SIGKILL される。終わりは、すでに `Browser.Close` が受け持っている |

## References

- 組織 ADR-030、ADR-025
- nlink-jp/mcp v0.3.0: `docs/ja/server-migration.ja.md`
- data-toolbox-mcp ADR-0013（家系 C の参照実装）
- asn-lookup ADR-0001（実際の相手の測り直し）
- issue nlink-jp/chrome-pilot-mcp#1
