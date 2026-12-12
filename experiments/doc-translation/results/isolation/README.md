# claude -p の隔離の確かめの記録

[0007](../../../../docs/experiments/0007-doc-translation.md) の「隔離の確かめ方」の根拠です。どれも Haiku（`--model haiku`）で、リポジトリの外の空のディレクトリで実行し、`--output-format stream-json --verbose` の出力を [scripts/sanitize_probe.py](../../scripts/sanitize_probe.py) で絞って保存しました。アカウントの情報、session_id、作業ディレクトリのパス、利用者が入れたプラグインとエージェントの名前は残していません。

| ファイル | 実行した設定 | 入力のトークン数（`input_tokens`、キャッシュの書き込み、読み出しの合計） | 返事 |
| --- | --- | --- | --- |
| [say-hello-setting-sources-user.json](say-hello-setting-sources-user.json) | `--setting-sources user`、`CLAUDE_CODE_DISABLE_CLAUDE_MDS=1` | 804 | 日本語 |
| [say-hello-setting-sources-empty.json](say-hello-setting-sources-empty.json) | `--setting-sources ""`、`CLAUDE_CODE_DISABLE_CLAUDE_MDS=1` | 655 | 英語 |
| [context-question.json](context-question.json) | 採用した隔離の設定（下の注を見る）で、呼べるツールと受け取った文脈を尋ねた | 716 | ツールはなく、文脈はアカウントと環境の情報だけと答えた |
| [structured-output.json](structured-output.json) | 採用した隔離の設定と `--json-schema`（`--disallowedTools` なし） | 1,276 | `tools` が `["StructuredOutput"]` で、`structured_output` が返った |

保存していないもの（実行したときの画面の出力だけが記録で、results/ に生の出力はありません）:

- `--setting-sources user` で CLAUDE.md を止めない設定の 1,498 トークン（返事は日本語）。
- `--setting-sources ""` で CLAUDE.md を止めない設定の 655 トークン（返事は英語）。

注:

- 上の4つのうち最初の3つは、`--tools "" --disallowedTools "*"` を付けて実行しました。`--json-schema` は付けていません。訳すときの設定（`--disallowedTools` なし、`--json-schema` あり）とは違います。
- 最初の2つは `--settings '{"disableAllHooks":true}'` で、`syncClaudeAiPlugins` と `syncClaudeAiSkills` は付けていません。3つ目と4つ目は、訳すときと同じ `--settings` です。
- 返事が日本語になったのは、利用者の設定ファイル（user）に `language` の設定があるためです。
