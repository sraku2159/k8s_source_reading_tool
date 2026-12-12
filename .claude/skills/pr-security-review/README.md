# pr-security-review

`SKILL.md` は、Anthropic の公式の security-review プロンプトを手を加えずに取り込んだもの。`.github/workflows/security-review.yml` がベースブランチの版を取り出して、`/pr-security-review` で呼ぶ。

- 取り込み元: https://github.com/anthropics/claude-code-security-review/blob/0c6a49f1fa56a1d472575da86a94dbc1edb78eda/.claude/commands/security-review.md
- ライセンス: MIT（同じディレクトリの `LICENSE`。取り込み元の `LICENSE` の写し）
- 名前を `security-review` にしていないのは、Claude Code の組み込みの `/security-review` と区別するため。

## 更新のしかた

1. 取り込み元の最新のコミットの `.claude/commands/security-review.md` を `SKILL.md` に上書きする。
2. 上のコミットの ID を書き換える。
3. 公式のプロンプトに足したいことは `SKILL.md` に書かず、ワークフローの `--append-system-prompt` に書く。`SKILL.md` を取り込み元と同じに保ち、更新を上書きだけで済ませるため。
