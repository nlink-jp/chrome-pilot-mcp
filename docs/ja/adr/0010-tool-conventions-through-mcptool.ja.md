# ADR-0010: ツールの作法を nlink-jp/mcptool にする

| 項目 | 値 |
|-------|-----|
| Status | **Accepted**（2026-11-29） |
| Date | 2026-11-29 |
| Binds | chrome-pilot-mcp |
| Decision makers | nlink-jp maintainers |
| Triggered by | 組織 ADR-031（MCP のツールの作法を 1 つのモジュールに置き、サーバは写すのをやめる）。issue nlink-jp/chrome-pilot-mcp#2 |

## Context

ADR-0009 で、プロトコル層は nlink-jp/mcp に移った。その上の作法は、data-toolbox-mcp から写したまま残っていた。

- `internal/mcpserver`（`New`・`RegisterTool`・`Tool`・`RawResult`・`RequestMeta`、結果と誤りの写し）
- `internal/transport`（入出力の入れ物）
- `internal/workdir`（`NewResolverFor(places…)`。pathguard の判定と `_meta` を `toolerr` の誤りに写す層）
- ハンドラごとの `decodeArgs`（encoding/json の読み取り）
- `internal/toolerr` の `Error` 型（`New`・`Newf`・`WithDetails`・`Is`）
- 起動のつなぎ（`notifyContext`）

chrome-pilot-mcp は家系 C で、ジョブの管理は持たない。work_dir を取るツールは 5 本ある（`take_screenshot`・`screencast_start`・`upload_file` は必須、`navigate_page`・`new_page` はローカルファイルのときだけ）。

## Decision

mcptool の移行の方針（`docs/ja/migration.ja.md`、v0.1.6 まで）に従う。このリポに当たる項目は次のとおり。

1. **ツールの登録（方針 §2.1）**:
   - 記述は `mcptool.Tool` にする。`tools.RegisterAll(ms, m)` は、27 本を `mcptool.Add` と `AddNoArgs` で登録順に登録し、誤りを返す。
   - 引数を取らない `list_pages`・`take_snapshot`・`screencast_stop` は `AddNoArgs` にする。
   - トップレベルの `additionalProperties:false` は、`closed()` が 1 か所で足す。後から足すツールが忘れることはない。入れ子のオブジェクトは、宣言したままにする。
   - `internal/mcpserver`・`internal/transport` は消す。
2. **誤りの型（方針 §1）**: `internal/toolerr` はコードの定数だけにする。`CodeInvalidArguments`・`CodeMissingArgument` は mcptool の定数を指す。誤りは `mcptool.NewError`・`Errorf`・`With`・`WithDetails` で作る。
3. **ハンドラと誤り（方針 §2.2）**: ハンドラは、読み取り済みの引数の構造体を受け取る。下の層の誤りを写す `mapErr` は、`wrap`・`wrap0` の 1 か所のまま変えない。引数の検査は `args.go` の 2 つにそろえる。

   | 場面 | いま | これから | details |
   |---|---|---|---|
   | 必須の引数を省いた（`null` も） | ハンドラの `missing_argument`（「uid is required」など） | mcptool の `missing_argument`（`missing required argument "uid"`） | `argument: <名前>` |
   | 必須の文字列が空 | `missing_argument` | `invalid_arguments`（文は「uid is required」のまま） | `argument: <名前>` |
   | 必須の文字列が空白だけ | 通っていた（Chrome で要素が見つからない、など） | `invalid_arguments`（空と同じ） | `argument: <名前>` |
   | `drag`・`upload_file` の 2 つの引数 | 1 つの文で 2 つを挙げていた | 1 つずつ名前を挙げる | `argument: <名前>` |
   | `resize_page` の幅・高さが 0 以下 | `invalid_arguments`（2 つを 1 文で） | `invalid_arguments`（「width must be a positive integer」） | `argument: <名前>` |
   | `fill_form` の `elements` が空 | `missing_argument` | `invalid_arguments` | `argument: "elements"` |
   | `fill_form` の要素の `uid` が空・空白 | Chrome で要素が見つからない | `invalid_arguments`（「elements[0].uid is required」） | `argument: "elements"` |
   | `fill_form` の要素の `value` を省いた（`null` も） | 欄を黙って空にしていた | `invalid_arguments`（「elements[0].value is required ("" clears the field)」） | `argument: "elements"` |
   | `wait_for` の `text`・`selector` がどちらも無い | `missing_argument` | `missing_argument`（文はいまのまま） | `one_of: ["text","selector"]` |
   | `wait_for` の 2 つが両方ある | `invalid_arguments` | `invalid_arguments`（文はいまのまま） | `one_of: ["text","selector"]` |
   | `wait_for` の `selector` が空白だけ | ページの中で構文の誤り | `invalid_arguments` | `argument: "selector"` |
   | 値の誤り（`action`・`key`・`submitKey`・`format`・`colorScheme`・`networkConditions`・`geolocation`・`viewport`・`extraHttpHeaders`・`state`・`filePath`・消えた `msgid`・`reqid`） | `invalid_arguments`（details 無し） | `invalid_arguments`（文はいまのまま） | `argument: <名前>` |
   | `resize_page` の幅・高さが整数でない | スキーマは number、読むのは整数（「must be a number」と食い違う） | スキーマを integer にする | `argument: <名前>` |
   | 録画中のページでもう一度 `screencast_start` | `invalid_arguments` | `screencast_active`（状態の誤り） | 無し |
   | 未知の名前・大文字小文字の違う名前・型の誤り | `invalid_arguments`（encoding/json の文。大文字小文字の違いは通っていた） | `invalid_arguments`（mcptool の `unknown argument "…"`・`argument "…" must be …`） | `argument: <名前>` |

   `fill` の `value` と `type_text` の `text` は、空の文字列を値として受け取る（欄を空にする、何も打たない）。どちらも省いたときだけ断る。

   `emulate` と `type_text` は、すべての引数を検めてから何かを適用する（下の「見つけた不具合」）。
4. **work_dir（方針 §2.4）**:
   - リゾルバは `mcptool/workdir.New(pgwd.Options{Protected: m.protectedPlaces(), RequiredHint: …})` にする。
   - `RequiredHint` の文はいまのまま（「Results come back as paths, and a path you cannot open is worth nothing.」）。`work_dir_required` の文は一字も変わらない。
   - 作業ディレクトリは、これまでどおり `Manager.workDir` が `Resolve(ctx, args.WorkDir)` で得る。スキーマで `work_dir` を必須にしたツールも、`_meta` だけで渡す呼び出しを断らない（mcptool v0.1.5 以上）。
   - `LocalPath`・`OutboundPath` の `(reason, why)` は、`details.reason` にそのまま使う。
   - `internal/workdir` は消す。
5. **起動（方針 §2.3）**:
   - `serve` は `newServer` で `mcptool.New` を作り、`RegisterAll` で登録し、`serve.Run` で走らせる。入出力は `Run` に渡された stdin・stdout で、ログは stderr の slog を `mcptool.Options{Logger}` と `serve.Options{Logger}` に渡す。
   - mcptool の既定（`Workers` 1・`QueueDepth` 256）は、ADR-0009 の値と同じである。instructions はいまのまま送る。
   - Chrome を閉じて捨て用のプロファイルを消す `Manager.Shutdown` は、これまでどおり `serve.Run` が戻った後の defer で走る。SIGINT・SIGTERM は `serve.Run` が受け持つ。
   - ローカルの `serve` 関数は、パッケージ名と重なるので `serveMCP` にする。
6. **試験（方針 §5）**:
   - ハンドラを直に呼ぶ試験の `callTool` は、引数を構造体に厳しく読み（未知の名前は落ちる）、`wrap` を通す。ブロックの結果は、捨て駒のツールに返させて mcptool 越しに読む（`blocksOf`）。
   - 契約の試験は `tools/list` の本物の答えで回す（`registeredTools`）。
   - 本物のツールの表に対して、`tooltest.ProbeMatrix` と `tooltest.SchemaContract` を当てる。
   - 全ツールで、未知の名前と大文字小文字の違う名前を名前つきで断り、Chrome に何も届かないことを確かめる。
   - Chrome に届く前の断り 32 通りを、答えの全体（コード・文・details）で比べる。
   - work_dir の経路: `_meta` だけで渡すと仕事をし、引数が `_meta` に勝ち、どちらも無ければ `work_dir_required` を一字一句比べる。
   - 結果が `<`・`>`・`&` を逃がさずに届くこと、`serve` が `Workers`・`QueueDepth` を設定しないこと（AST）、mcptool の警告が stderr に届くことも確かめる。
   - 移行の前後を `mcpsnap` v0.1.6 で比べる。前は v0.11.0、後は `dist/` のバイナリで、どちらも HOME を切り離して走らせた。`list_pages` は呼ばない（Chrome を起動する）。送る 98 の呼び出しはどれも読み取りで断られ、Chrome は起動しない。
7. **依存**: `github.com/nlink-jp/mcptool` v0.1.6 を足す（work_dir を取るサーバの下限は v0.1.5。方針 §2.4）。`github.com/nlink-jp/mcp` は v0.4.0 になる（mcptool が求める）。依存の決まりのとおり、どちらも標準ライブラリだけで書かれた nlink-jp のモジュールである。
8. **版**: minor を上げる（v0.12.0）。

## 外から見える変化（mcptool の詳細設計 §5.1 から）

- 引数の誤りに `details.argument` が入る。必須の欠けは `missing_argument`、空・空白だけは `invalid_arguments` になる（3 の表）。
- 大文字小文字の違う名前を断る。27 本のスキーマのトップレベルが `additionalProperties:false` になる。
- `<`・`>`・`&` は逃がさずに届く（`\u003c`・`\u003e`・`\u0026` ではなく、そのまま）。値は同じ。結果（ページの URL・タイトル・スナップショット・コンソールの文など）と誤りの文に当たる。
- 書き出せない結果は、JSON-RPC の誤りではなく `internal_error` の結果になる。コードを持たない誤りは、平文ではなく `internal_error` の JSON になる。
- 1 つの呼び出しに誤りが重なると、最初に報告するものが変わることがある（未知 → 欠け → 型）。

`mcpsnap` で見えた差は、引数の誤りの `details.argument` と、スキーマの `additionalProperties:false` だけである。instructions とツールの並び・記述は変わらない。

これらは 1 つのコミットにする。どれも殻を mcptool に替えたことから出るもので、切り離せない。

## 見つけた不具合（移行で閉じる）

- 引数の読み取りが encoding/json だったので、大文字小文字の違う名前（`URL`・`Work_dir` など）を宣言した名前として受け入れていた。mcptool は区別して断る。
- スキーマが閉じていなかった（トップレベルに `additionalProperties:false` が無い）。引数を検める側の利用者には、打ち間違いがそのまま通って見えていた。`closed()` が全ツールで閉じる。
- `list_pages` は引数を読まず、未知の名前を受け入れていた。`AddNoArgs` で mcptool が断る。
- 必須の文字列が空白だけのとき、検査を通って Chrome まで届いていた。空と同じく断る。
- コードを持たない誤りが平文で、書き出せない結果が JSON-RPC の誤りで返っていた。`internal_error` にした。

この移行の独立検証で見つかったもの（v0.11.0 からあった。同じ版で直す）:

- **操作していた Chrome が終わる・落ちる・閉じられると、サーバを起動し直すまで、すべての呼び出しが「cdp: connection closed」で失敗した。** 次の呼び出しで新しい Chrome を起動し（attach なら接続し直し）、古いページ・uid・ダイアログ・ファイルの許可・録画を捨てて、`browser_restarted`（再試行できる）で答える。知っていたページや uid に黙って別のものを当てないため、見つけた呼び出しは成功させない。接続は原子的なポインタにした（フレームの確認・Fetch の見張り・録画のタイマーが m.mu の外で読む）。利用者の判断で、この版に入れた。2 回目の検証で、次も合わせて直した。
  - つなぎ直しが一度失敗すると、次の呼び出しが `browser_restarted` を言わずに新しい Chrome で進んだ。古いものを捨てたときに「報告待ち」を立て、`browser_restarted` を答えるまで下ろさない。
  - 接続が無い間（つなぎ直しの失敗の後など）、裏の処理が nil の接続を呼んで panic しえた。接続が無いときは、どの呼び出しにも `cdp.ErrClosed` を答える閉じた接続を返す。
  - 呼び出しの最中に Chrome が落ちると「cdp: connection closed」の `internal_error` だった。`browser_closed`（再試行できる）にした。記録だけを読む `handle_dialog`・`get_console_message`・`get_network_request` も、落ちたことに気付いてつなぎ直す（まだ一度も起動していなければ起動しない）。
  - 接続だけが切れて Chrome は生きているとき、10 秒待ってから強制終了していた（永続のプロファイルなら書きかけを失う）。CDP で閉じさせられないこのときは、まず SIGTERM を送り、行儀よく終わるのを猶予の間待ってから強制終了する。サーバの終了で CDP の `Browser.close` を送ったときは、その終わり方に信号を重ねないよう、猶予の間は待つだけにし、終わらなければ SIGTERM、それでも終わらなければ強制終了する（3 回目の確認の指摘）。
  - 書き込みに失敗したとき（読み取りが切断に気付く前）も、接続が切れたものとして `browser_closed` で答える。
  - 落ちた Chrome のコンソールとネットワークの記録は、つなぎ直しても残し、ID で読める（落ちた理由の手がかりになる）。新しい Chrome が使い直す要求 ID の索引だけを捨てる。
  - attach のし直しの失敗が `browser_launch_failed` だった（起動はしていない）。`attach_failed` にした。報告の文も attach では「接続し直した」と言う。
- `emulate` は、後ろの引数を、前の引数を適用した後で検めていた（`colorScheme: "dark"` の後の誤った `viewport` で、ページは暗いまま断られた）。`type_text` は、誤った `submitKey` を、文字を打った後で断っていた。どちらも、すべての引数を検めてから適用する。
- `fill_form` の要素の `value` を省くと、欄を黙って空にしていた（mcptool は入れ子の必須を検めない）。断る。`fill_form` は、すべての uid を確かめてから入力する（後ろの古い uid で、途中まで入力されたまま断られていた）。
- `resize_page` のスキーマは number、読むのは整数で、`1.5` を「must be a number」で断っていた。integer にした。
- 値の誤りの多くに `details.argument` が無かった。全部に付けた（`wait_for` の `text`・`selector` の組み合わせの誤りは、どちらか 1 つの名前ではなく `details.one_of` を持つ）。
- 録画中の二度目の `screencast_start` が `invalid_arguments` だった。状態の誤りなので `screencast_active` にした。

## Consequences

- `internal/tools` に残るのは、ツール、その検査、Chrome の操作と、work_dir の置き場の決まり（`protectedPlaces`・`confine.go`）だけになる。`internal/toolerr` には、コードの定数だけが残る。
- 作法の不具合は mcptool で一度直せば、下限を上げたときに届く。

## Alternatives considered

| 案 | 採らない理由 |
|---|---|
| `internal/mcpserver` を mcptool の上の薄い層として残す | 写しを残すことになり、ADR-031 の目的に反する。ツールの登録はすでに mcptool の形で書ける |
| 空の文字列を `missing_argument` のままにする | 省いた（mcptool の `missing_argument`）と、書いたが空（値の誤り）の区別が、家系の他のサーバと食い違う |
| `fill_form` の要素の `uid` の検査を mcptool のスキーマ検査に任せる | mcptool は入れ子のスキーマを検めない（設計の範囲外）。空の `uid` は Chrome に届いてから見つからないと分かる |

## References

- 組織 ADR-031（作法の層を 1 つのモジュールに置く）
- nlink-jp/mcptool v0.1.6: `docs/ja/migration.ja.md`・`docs/ja/design.ja.md` §5.1
- ADR-0009（プロトコル層）・ADR-0007（pathguard）・ADR-0005（work_dir の契約）
