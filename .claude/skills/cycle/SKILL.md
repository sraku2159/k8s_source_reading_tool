---
name: cycle
description: GitHub の Issue を1つ選び、実装、検証、PR、レビューへの対応までを回す。「次の作業を進めて」「サイクルを回して」と言われたとき、スケジュールで起動されたとき、作業中の PR のレビューに対応するときに使う。
---

# 1つの Issue を片付けるサイクル

リポジトリは `sraku2159/k8s_source_reading_tool`。GitHub の操作はすべて REST の `gh api` で行う（GraphQL はこのセッションから使えない）。人に質問せずに進め、判断したことは PR か Issue のコメントに残す。

## 0. 作業中の PR を先に片付ける

自分のブランチ（`issue-` で始まる）の開いている PR を確かめる。

```bash
gh api 'repos/sraku2159/k8s_source_reading_tool/pulls?state=open&per_page=100' \
  --jq '.[] | select(.head.ref | startswith("issue-")) | {number, head: .head.ref}'
```

未解決のレビューのスレッドがある PR があれば、手順 9 から始める。

```bash
gh api repos/sraku2159/k8s_source_reading_tool/pulls/<PR>/ccr/review_threads
```

## 1. Issue を選ぶ

```bash
gh api 'repos/sraku2159/k8s_source_reading_tool/issues?state=open&labels=ready&per_page=100' \
  --jq '.[] | select(.pull_request | not) | {number, title, labels: [.labels[].name]}'
```

- `in-progress`、`blocked`、`needs-decision` が付いたものは選ばない。
- 本文の「依存」に並んだ Issue がすべて閉じているものだけを選ぶ。
- `step:` の数字が小さいもの、その中では番号が小さいものから選ぶ。
- 選べる Issue がなければ、`needs-decision` の Issue の一覧をまとめて報告して終える。

## 2. 着手を宣言する

```bash
gh api -X POST repos/sraku2159/k8s_source_reading_tool/issues/<N>/labels -f 'labels[]=in-progress'
gh api -X DELETE repos/sraku2159/k8s_source_reading_tool/issues/<N>/labels/ready
gh api -X POST repos/sraku2159/k8s_source_reading_tool/issues/<N>/comments -f body='着手しました。ブランチ: issue-<N>-<短い名前>'
```

宣言のあとでコメントを読み直し、自分より前に別の着手のコメントがあれば、自分のラベルとコメントを戻して手順 1 に戻る。

## 3. ブランチを作る

```bash
git fetch origin main
git worktree add ../wt/issue-<N> -b issue-<N>-<短い名前> origin/main
```

以降の作業は worktree の中で行う。

## 4. テストを先に書く

Issue の「対応する受入条件」の行を、自動テストにする。UI の操作のように自動にできない行は、確かめる手順と結果を PR の「テスト」に書く。

## 5. 実装する

CLAUDE.md の「構造の決まり」に従う。変えるのは Issue の「触る範囲」だけにする。interface を変える必要が出たら、フェイク実装で進め、interface の変更を `interface` ラベルの新しい Issue にする。

## 6. 検証する

CLAUDE.md の「検証」のコマンドをすべて実行し、すべて通す。出力は PR に貼るので残しておく。

## 7. 自己レビュー

`diff-reviewer` サブエージェントに、Issue 番号と `git diff origin/main...HEAD` の対象を渡す。自己レビューは PR ごとに1回だけにする。Important の指摘は直して手順 6 の検証をやり直すが、`diff-reviewer` はもう一度動かさない。直したことの確かめは GitHub のレビューに任せる。`/code-review` と `/security-review` は PR を出すと GitHub で動くので、手元では実行しない。

## 8. PR を出す

```bash
git push -u origin issue-<N>-<短い名前>
gh api repos/sraku2159/k8s_source_reading_tool/pulls \
  -f title='<Issue のタイトル>' -f head='issue-<N>-<短い名前>' -f base=main \
  -f body="$(cat <<'EOF'
（.github/pull_request_template.md の見出しをすべて埋めた本文。最後に Closes #<N>）
EOF
)"
```

レビューはすぐには終わらないので、待たずに次の Issue に移ってよい。次の Issue は、新しいセッションか `/clear` のあとで手順 1 から始める（会話が長いほど、1回の応答で送るトークンが増える）。

## 9. レビューに対応する

1. PR のコメントとスレッドを読む: `gh api repos/sraku2159/k8s_source_reading_tool/issues/<PR>/comments` と `gh api repos/sraku2159/k8s_source_reading_tool/pulls/<PR>/ccr/review_threads`
2. 指摘ごとに、直すか、直さない理由を返信する。直したときも何をどう直したかを返信する。「コードレビュー」のコメントの指摘（F1 など）には、`F1: 直した`、`F1: 誤り`、`F1: 見送り` から始まる行を PR にコメントする（誤った指摘の割合を数えるため）。
3. 対応したスレッドを解決する: `gh api -X POST repos/sraku2159/k8s_source_reading_tool/pulls/<PR>/ccr/comments/<comment_id>/resolve`
4. 手順 6 と 7 をやり直して push し、PR に `/re-review` とコメントする。
5. 再レビューは最初のレビューを含めて3ラウンドまで。上限に達したら、アプローチを見直した案を Issue に書き、`needs-decision` を付ける。
6. 同じ種類の指摘が繰り返し出たら、lint のルール、テスト、CLAUDE.md、REVIEW.md のどれかに決まりを足す提案を PR か Issue に書く。

## 10. 終える

- マージは人間が行う。指摘がすべて解決したら、Issue に「レビュー対応済み、マージ待ち」とコメントする。
- 区切り（`step:`）の最後の Issue なら、その区切りの受入条件をまとめて確かめ、結果を Issue にコメントする。
- 時間が残っていれば手順 0 に戻る。
