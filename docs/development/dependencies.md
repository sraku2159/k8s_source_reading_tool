# 依存の更新

依存のパッケージ、ツール、Docker のイメージ、GitHub Actions を、CI を動かす回数を増やさずに更新し続けるための決まりです（2027-01-02 決定）。

## 更新の時期

| いつ | 何をする | CI |
| --- | --- | --- |
| 週1回 | 既知の脆弱性だけを調べ、前に調べたときになかったものを知らせる | 使わない |
| 影響する脆弱性が見つかったとき | その脆弱性を直す PR を作る | PR ごと |
| 月1回 | ほかの更新を1本の PR にまとめる | 1回分 |

## 更新の決まり

- 公開から7日たったバージョンを選ぶ。乗っ取られたパッケージは公開から数日で見つかって消されることが多いため。影響する脆弱性を直すときは、7日を待たなくてよい。
- 月1回の PR に入れるのは、手元のテストで確かめられるパッチとマイナーの更新にする。画面に出るパッケージは Mac で表示を確かめてからマージする。
- メジャーバージョンの更新と、Kubernetes のライブラリ（k8s.io/*）、Delve、gopls の更新は、1つずつ別の PR にする。動作が変わることがあるため。
- 影響しない脆弱性を残すときは、ID、影響しない理由、確かめた日を Issue に書く。例: DOMPurify の2件（[#312](https://github.com/sraku2159/k8s_source_reading_tool/issues/312)）。
- GitHub Actions はタグではなくコミットの SHA で指定し、後ろにバージョンをコメントで書く。タグは別のコミットに付け替えられ、気づかないうちに CI で動くコードが変わるため。
- このツールが読む Kubernetes と etcd のソースの依存は、対象にしない。

## バージョンを書いてある場所

| 対象 | 場所 |
| --- | --- |
| Go | `go.mod`、`ui/go.mod`、`mise.toml`、`Dockerfile`、`.github/review/go.mod`（同じバージョンにする） |
| Node.js | `mise.toml`、`Dockerfile`（同じバージョンにする） |
| Go のライブラリ | `go.mod`、`.github/review/go.mod` |
| 画面のパッケージ | `ui/package.json`、`ui/package-lock.json` |
| .proto の生成ツール | `mise.toml` |
| gopls、mise、Debian | `Dockerfile` |
| GitHub Actions | `.github/workflows/` |

`experiments/` の `go.mod` は試したときのバージョンの記録なので更新しない。

## 脆弱性の調べ方

リポジトリの直下で実行する。Go の標準ライブラリの脆弱性は実行した Go のバージョンで判定されるので、`go.mod` と同じバージョンの Go を使う。

```sh
go_version=go$(sed -n 's/^go //p' go.mod)
GOTOOLCHAIN=$go_version go run golang.org/x/vuln/cmd/govulncheck@latest ./...
(cd .github/review && GOTOOLCHAIN=$go_version go run golang.org/x/vuln/cmd/govulncheck@latest ./...)
(cd ui && npm audit --package-lock-only)
```

脆弱性のデータベース `vuln.go.dev` につながらない環境では、`govulncheck` に `-db https://storage.googleapis.com/go-vulndb` を付ける。

## Docker のイメージ

`kaidoku-dev up` は Docker のキャッシュを使うので、`Dockerfile` が変わらないかぎり、Debian のパッケージは初めに作ったときのまま新しくならない。月1回、元のイメージを取り直してから起動する。

```sh
docker pull debian:trixie-slim
kaidoku-dev up
```
