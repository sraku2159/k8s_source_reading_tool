package main

import (
	gitlineinfo "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/lineinfosource/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/lineinfosource/github"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 周辺情報: 行を変更した PR の履歴を、取得の実装（sourcefetcher/git）が gitCacheDir に作るクローンの
// git log -L から読む。トークンがあれば、GitHub の GraphQL の API で PR の本文を引いて KEP を添える。
//
// GitHub の blame で最後の1件だけを引く github.Source は、PR の履歴を返せないので、取得元としては登録しない
// （KEP を引く役として使う）。
func init() {
	lineInfoSources.Register(gitlineinfo.Name, func(env Env) (port.LineInfoSource, error) {
		// トークンは画面から変わるので、行を調べるたびに読む。
		details := func() (gitlineinfo.Details, error) {
			if env.GitHubToken == nil {
				return nil, nil
			}
			token := env.GitHubToken.Token()
			if token == "" {
				return nil, nil
			}
			return github.New(github.Config{Token: token, Endpoint: env.GitHubEndpoint})
		}
		return gitlineinfo.New(gitlineinfo.Config{CacheDir: gitCacheDir(env), Details: details})
	})
}
