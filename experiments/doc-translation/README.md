# 英語のドキュメントの翻訳の実験

[0007 英語のドキュメントの翻訳](../../docs/experiments/0007-doc-translation.md)で試したコードと手順です。結果と比べた内容は 0007 に書きます。このディレクトリは独立した Go のモジュールで、リポジトリの中心のパッケージからは使いません。

## 置いたもの

| パス | 内容 |
| --- | --- |
| `testdata/help/` | v1.36.0 のバイナリの `--help` の出力（kube-apiserver、kube-controller-manager、kube-scheduler） |
| `helpparse/` | `--help` の出力を解析して、フラグ名、型、説明文、デフォルト値、非推奨の理由を取り出す |
| `verbatim/` | 原文のまま残す語（フラグ名、URL、パス、値、識別子など）を取り出し、訳文に残っているかを確かめる |
| `glossary/` | 用語集（`glossary.tsv`）と、決めた訳語が使われているか、使わない訳語が混ざっていないかの確かめ |
| `check/` | 上の2つの確かめを1件ずつ行い、全体を集計する。用語集の外の語のぶれの候補（`mixedWords`）も挙げる |
| `units/` | 同じ説明文を1つにまとめた「訳す単位」を作る |
| `claudecli/` | Claude Code の `claude -p` を、利用者の設定や CLAUDE.md を読ませずに呼ぶ |
| `cmd/extract` | `--help` から `results/flags.json` と `results/units.json` を作る |
| `cmd/claudetranslate` | `claude -p` で訳し、訳文と計測した値を書き出す。渡した指示文（`system-prompt.md`）と呼び出しごとの入力（`batches/NN.input.json`）も書き出す。`-dry-run` では claude を呼ばずに、この2つだけを書き出す |
| `cmd/evaluate` | 訳文を確かめて集計する。`-compare` で2つの訳文の違いを数え、`-glossary` で別の用語集を使う |
| `argos/translate.py` | Argos Translate（オフラインの翻訳モデル）で訳す |
| `prompt/system.md` | `claude -p` に渡す指示文の雛形。`{{GLOSSARY}}` に用語集が入る |
| `scripts/` | `--help` の取得、Argos の実行、呼び出しごとの記録の集計、用語集の語ごとの訳され方の集計（`term_usage.py`）、一部を訳し直した訳文の全件への差し替え（`merge_translations.py`）、訳し直す前と後の語の比較（`term_diff.py`）、隔離の確かめの出力の整理（`sanitize_probe.py`） |
| `results/` | 訳文（`translations.json`）、計測した値（`run.json`）、確かめの集計（`eval.json`）、読んで判定した結果（`review.tsv`） |
| `results/claude-*/input-reconstructed/` | 訳したときに渡した指示文と入力を、作業の履歴から作り直したもの（訳したときは記録していなかった） |
| `results/claude-sonnet-glossary44/` | 44 語の用語集で、Sonnet でぶれた4語を含む 21 件（`ids.txt`）だけを訳し直した結果と、全件に差し替えた訳文（`merged-translations.json`）と、その確かめの集計（`merged-eval.json`）、訳し直す前と後の語の比較（`term-diff.jsonl`） |
| `results/claude-haiku-pilot/` | 最初に2件だけ訳した試し |
| `results/argos-placeholder/repeats/` | 同じ入力で Argos をくり返し訳した結果と、読んで判定したときの訳文 |
| `results/isolation/` | `claude -p` の隔離の確かめの出力 |

## 手順

すべてこのディレクトリで実行します。

1. `--help` を取る。OrbStack のマシンの中のバイナリを動かすだけで、マシンの中のファイルは変えない。

   ```sh
   scripts/fetch-help.sh kaidoku-exp /home/<user>/kubernetes/_output/local/bin/linux/arm64 testdata/help
   ```

2. 訳す単位を作る。

   ```sh
   go run ./cmd/extract -help-dir testdata/help -out results
   ```

3. `claude -p` で訳す。サブスクリプションでログイン済みの `claude` を使う。`results/claude-<モデル>/` に書き出す。

   ```sh
   go run ./cmd/claudetranslate -model haiku -out results/claude-haiku
   go run ./cmd/claudetranslate -model sonnet -out results/claude-sonnet
   # 2回訳して違いを数えるときは、同じ 20 件だけをもう一度訳す
   go run ./cmd/claudetranslate -model haiku -ids results/review-sample-ids.txt -out results/claude-haiku-rerun20
   # ぶれた語を用語集に足したあと、その語を含む説明文だけを訳し直し、全件の訳文に差し替える
   go run ./cmd/claudetranslate -model sonnet -ids results/claude-sonnet-glossary44/ids.txt -out results/claude-sonnet-glossary44
   python3 -I scripts/merge_translations.py results/claude-sonnet/translations.json results/claude-sonnet-glossary44/translations.json results/claude-sonnet-glossary44/merged-translations.json
   ```

4. Argos Translate で訳す。作業ディレクトリ（リポジトリの外）に Python 3.12 の仮想環境と翻訳モデル（約 120 MB）を置く。`uv` が要る。

   ```sh
   scripts/run-argos.sh /path/outside/repo placeholder
   scripts/run-argos.sh /path/outside/repo raw
   ```

5. 確かめて集計する。

   ```sh
   go run ./cmd/evaluate -set results/claude-haiku/translations.json -out results/claude-haiku/eval.json
   go run ./cmd/evaluate -set results/claude-haiku/translations.json -compare results/claude-haiku-rerun20/translations.json
   python3 -I scripts/sum_batches.py results/claude-haiku results/claude-sonnet
   # 訳したときの 37 語の用語集で確かめる（用語集の先頭から、あとで足した 7 語の前まで）
   go run ./cmd/evaluate -glossary <37 語の TSV> -set results/claude-haiku/translations.json
   # あとから足した語が、説明文ごとにどう訳されたかを数える
   python3 -I scripts/term_usage.py results/claude-sonnet/translations.json '(?i)\bsigners?\b'
   # 訳し直す前と後で、説明文ごとにカタカナと漢字の語の集合を比べる
   python3 -I scripts/term_diff.py results/claude-sonnet/translations.json results/claude-sonnet-glossary44/translations.json results/units.json > results/claude-sonnet-glossary44/term-diff.jsonl
   ```

   規則（`verbatim/`）や用語集（`glossary/glossary.tsv`）を変えたら、`go run ./cmd/extract` で `results/units.json` を作り直してから確かめる。

## テスト

すべてこのディレクトリで実行します。

```sh
gofmt -l .
go vet ./...
go test ./...
python3 -I -m unittest discover -s argos
python3 -I -m unittest discover -s scripts
```

## claude -p の隔離

`--bare` はサブスクリプションのログインを読まないので使えません（[Run Claude Code programmatically](https://code.claude.com/docs/en/headless) の「Start faster with bare mode」）。代わりに次のようにして、利用者の設定、CLAUDE.md、hooks、MCP、ツールが訳文に入らないようにします。フラグの意味は [CLI reference](https://code.claude.com/docs/en/cli-reference)、環境変数は [Environment variables](https://code.claude.com/docs/en/env-vars) によります。

| 手段 | 防ぐもの |
| --- | --- |
| リポジトリの外の空のディレクトリ（`os.MkdirTemp`）で動かす | 作業ディレクトリの CLAUDE.md と `.claude/` |
| `CLAUDE_CODE_DISABLE_CLAUDE_MDS=1` | user、project、auto memory の CLAUDE.md |
| `CLAUDE_CODE_DISABLE_AUTO_MEMORY=1` | auto memory |
| `--setting-sources ""` | user、project、local の設定ファイル（`language` の設定、hooks、プラグインの有効化など）。空にしたときの動きは公式のドキュメントになく、実機の結果による |
| `--settings '{"disableAllHooks":true,"syncClaudeAiPlugins":false,"syncClaudeAiSkills":false}'` | hooks と、claude.ai から同期するプラグインとスキル |
| `--system-prompt-file` | 既定のシステムプロンプト（翻訳の指示文で置き換える） |
| `--tools ""` | 組み込みのツール。`--json-schema` の StructuredOutput ツールだけが残る |
| `--strict-mcp-config`（`--mcp-config` は渡さない） | MCP サーバー |
| `--disable-slash-commands`、`--no-session-persistence` | スキルとコマンド、セッションの保存 |

`--disallowedTools "*"` は StructuredOutput ツールも外し、`structured_output` が返らなくなるので使いません。公式の `--safe-mode` とは比べていません。確かめ方と結果は 0007 に書きます。
