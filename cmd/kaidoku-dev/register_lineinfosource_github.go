package main

import (
	"os"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/lineinfosource/github"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// GitHubTokenEnv は、周辺情報の取得に使う GitHub のトークンを渡す環境変数。トークンはリポジトリに置かず、起動する
// 人の環境から渡す。GitHub の GraphQL の API はトークンなしでは使えないので、空なら行の周辺情報の取得がエラーになる
// （起動はできる）。公開のリポジトリを読むだけなので、権限は読み取りだけでよい。
const GitHubTokenEnv = "KAIDOKU_GITHUB_TOKEN"

// 周辺情報: GitHub の GraphQL の API で、行を変更した PR と、PR に書かれた KEP を引く。
func init() {
	lineInfoSources.Register(github.Name, func(Env) (port.LineInfoSource, error) {
		return github.New(github.Config{Token: os.Getenv(GitHubTokenEnv)})
	})
}
