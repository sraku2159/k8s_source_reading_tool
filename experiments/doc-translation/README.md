# 英語のドキュメントの翻訳の実験

[0007 英語のドキュメントの翻訳](../../docs/experiments/0007-doc-translation.md)で試したコードと手順です。結果と比べた内容は 0007 に書きます。このディレクトリは独立した Go のモジュールで、リポジトリの中心のパッケージからは使いません。

## 置いたもの

| パス | 内容 |
| --- | --- |
| `testdata/help/` | v1.36.0 のバイナリの `--help` の出力（kube-apiserver、kube-controller-manager、kube-scheduler） |
| `helpparse/` | `--help` の出力を解析して、フラグ名、型、説明文、デフォルト値、非推奨の理由を取り出す |
| `verbatim/` | 原文のまま残す語（フラグ名、URL、パス、値、識別子など）を取り出し、訳文に残っているかを確かめる |
| `glossary/` | 用語集（`glossary.tsv`）と、決めた訳語が使われているか、使わない訳語が混ざっていないかの確かめ |
| `check/` | 上の2つの確かめを1件ずつ行い、全体を集計する |
| `units/` | 同じ説明文を1つにまとめた「訳す単位」を作る |
| `claudecli/` | Claude Code の `claude -p` を、利用者の設定や CLAUDE.md を読ませずに呼ぶ |
| `cmd/extract` | `--help` から `results/flags.json` と `results/units.json` を作る |
| `cmd/claudetranslate` | `claude -p` で訳し、訳文と計測した値を書き出す |
| `cmd/evaluate` | 訳文を確かめて集計する。`-compare` で2つの訳文の違いを数える |
| `argos/translate.py` | Argos Translate（オフラインの翻訳モデル）で訳す |
| `prompt/system.md` | `claude -p` に渡す指示文の雛形。`{{GLOSSARY}}` に用語集が入る |
| `scripts/` | `--help` の取得、Argos の実行、呼び出しごとの記録の集計 |
| `results/` | 訳文（`translations.json`）、計測した値（`run.json`）、確かめの集計（`eval.json`）、読んで判定した結果（`review.tsv`） |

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
   ```

## claude -p の隔離

`--bare` はサブスクリプションのログインを読まないので使えません（[Run Claude Code programmatically](https://code.claude.com/docs/en/headless) の「Start faster with bare mode」）。代わりに次のようにして、利用者の設定、CLAUDE.md、hooks、MCP、ツールが訳文に入らないようにします。フラグの意味は [CLI reference](https://code.claude.com/docs/en/cli-reference)、環境変数は [Environment variables](https://code.claude.com/docs/en/env-vars) によります。

| 手段 | 防ぐもの |
| --- | --- |
| リポジトリの外の空のディレクトリ（`os.MkdirTemp`）で動かす | 作業ディレクトリの CLAUDE.md と `.claude/` |
| `CLAUDE_CODE_DISABLE_CLAUDE_MDS=1` | user、project、auto memory の CLAUDE.md |
| `CLAUDE_CODE_DISABLE_AUTO_MEMORY=1` | auto memory |
| `--setting-sources ""` | user、project、local の設定ファイル（`language` の設定、hooks、プラグインの有効化など） |
| `--settings '{"disableAllHooks":true,"syncClaudeAiPlugins":false,"syncClaudeAiSkills":false}'` | hooks と、claude.ai から同期するプラグインとスキル |
| `--system-prompt-file` | 既定のシステムプロンプト（翻訳の指示文で置き換える） |
| `--tools ""` | 組み込みのツール。`--json-schema` の StructuredOutput ツールだけが残る |
| `--strict-mcp-config`（`--mcp-config` は渡さない） | MCP サーバー |
| `--disable-slash-commands`、`--no-session-persistence` | スキルとコマンド、セッションの保存 |

`--disallowedTools "*"` は StructuredOutput ツールも外し、`structured_output` が返らなくなるので使いません。確かめ方と結果は 0007 に書きます。
