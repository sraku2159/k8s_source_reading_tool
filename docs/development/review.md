# レビューの流れ

Claude Code チームのコードレビューのやり方（[How the Claude Code team does code review](https://claude.dev/blog/solving-code-review-at-anthropic/)）を、このリポジトリの規模に合わせて取り入れています。目標は、人間がレビューに使う時間を減らしながら、revert と不具合を増やさないことです。

## 変更が通る段階

| 段階 | 誰が | 何をする | 仕組み |
| --- | --- | --- | --- |
| PR の前 | 実装したセッション | 検証のコマンドをすべて通し、新しいコンテキストのサブエージェントに diff を1回だけレビューさせる。`/code-review` と `/security-review` は GitHub で動くので、手元では実行しない | `/cycle`、`diff-reviewer` |
| 必須のチェック | CI | PR 本文の見出しがすべて埋まっているか。CLAUDE.md の「検証」のコマンド（lint、型の検査、ビルド、テストと契約テスト、依存の向きの検査）がすべて通るか | `pr-body.yml`、`ci.yml` |
| コードレビュー | Claude | PR を開いたときに1回レビューする。指摘は Important、Nit、Pre-existing に分けて重大度順に並ぶ | `claude-code-review.yml` |
| セキュリティレビュー | Claude | バグのレビューとは別に、悪用できる問題だけを見る。Anthropic の公式の security-review プロンプトを、ベースブランチの版のスキルで動かす（レビューされる PR 自身がレビューの指示を変えられないようにするため。ワークフローや CLAUDE.md は PR の版が読まれる）。指摘ごとにサブタスクで偽陽性を除き、確信度の高いものだけを報告する。報告は、Claude ではなくワークフローのステップが PR のコメントに投稿する。サブスクリプションの OAuth トークンで動く | `security-review.yml`、`.claude/skills/pr-security-review` |
| 再レビュー | Claude | `/re-review` のコメントで、前回から後の差分だけをレビューする。最初のレビューを含めて3ラウンドまで | `claude-re-review.yml` |
| 承認とマージ | 人間 | 方向とスコープ、リスクの高いパス、証拠（テストの出力、スクリーンショット）を確かめてマージする | CODEOWNERS、ブランチ保護 |

## 費用

- Claude の利用: どのワークフローも `CLAUDE_CODE_OAUTH_TOKEN`（サブスクリプション）で動くので、API の従量課金にはならない。そのかわり、サブスクリプションの利用枠を使う。API キーに切り替えると従量課金になる。
- 公式の `anthropics/claude-code-security-review` Action と claude-security プラグインの Action は API キーだけに対応しているので使っていない。公式の Action と同じリポジトリにある security-review プロンプトをスキルとして取り込み、claude-code-action から呼ぶ。取り込んだ版と更新のしかたは `.claude/skills/pr-security-review/README.md` に書く。
- GitHub Actions の実行時間: private リポジトリでは、プランに含まれる枠（Free プランは月 12 ドル分）を使う。支払い方法を登録していなければ、枠を使い切った時点で止まり、課金はされない。

## レビューの指示の置き場所

- `CLAUDE.md`: すべての作業で読まれる。レビューでもこれに反する変更が指摘され、記述が古くなった場合も指摘される。
- `REVIEW.md`: レビューだけで使う指示。Important にするもの、Nit の上限、報告しないもの、必ず確かめること、報告の形を書く。
- ワークフローは REVIEW.md をベースブランチから読む。PR の中で REVIEW.md を変えても、その PR のレビューには効かない。REVIEW.md を変えるときは、先にその変更をマージする。
- `/code-review` プラグインは REVIEW.md を読まないので、ワークフローがシステムプロンプトに足して渡している。

## 指摘への対応

- 指摘は、直すか、理由を書いてスレッドを解決する。未解決のスレッドがあるとマージできないように、ブランチ保護で会話の解決を必須にする。
- 再レビューは3ラウンドまで。ブログでは、1つの PR が一晩で50回を超えるレビューと修正を繰り返した例と、指摘の対象の約59%が最初のレビューの時点ですでにあったコードだったことが紹介されている。そのため、再レビューは差分だけを見て、既出の指摘を繰り返さない。
- 同じ種類の指摘が繰り返し出るときは、lint のルール、テスト、CLAUDE.md、REVIEW.md のどれかに決まりを足して元から防ぐ。

## REVIEW.md の調整

最初の数週間は、指摘への反応（直した、誤りだった、意図的だった、重要でなかった）を見て REVIEW.md を調整します。誤りだった指摘が多い種類には根拠の条件を足し、重要でなかった指摘が多い種類は Nit に下げるか報告しないものに入れます。

## 初期設定（人間が行う）

- [ ] [Claude GitHub App](https://github.com/apps/claude) をこのリポジトリにインストールする
- [ ] シークレット `CLAUDE_CODE_OAUTH_TOKEN` を登録する（手元で `claude setup-token` を実行して作る）。3つの Claude のワークフローはどれもこのトークンで動き、利用はサブスクリプションの枠から引かれる
- [ ] main のブランチ保護: PR を必須にする、必須のチェックに `pr-body` と `check`（`ci.yml` のジョブ）を入れる、会話の解決を必須にする、新しい push で承認を取り消す、force push を禁止する
- [ ] Team / Enterprise の Code Review（マネージド）を使う場合は、`claude-code-review.yml` を消して二重のレビューを避ける

## 人間が見るところ

- 作るかどうか、方向とスコープ
- リスクの高い変更: 中心のパッケージの interface、`.github/`、`.claude/`、`CLAUDE.md`、`REVIEW.md`、`docs/requirements.md`
- ほかの実装が真似する設計（最初の拡張点の実装など）
- 証拠: テストの出力、実行したコマンドとその結果、スクリーンショット
