package main

import (
	"os"
	"path/filepath"

	gitlineinfo "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/lineinfosource/git"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/lineinfosource/github"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// GitHubTokenEnv は、周辺情報の取得に使う GitHub のトークンを渡す環境変数。トークンはリポジトリに置かず、起動する
// 人の環境から渡す。空でも行の PR の履歴は git から取れ、KEP だけが添わない。公開のリポジトリを読むだけなので、
// 権限は読み取りだけでよい。
const GitHubTokenEnv = "KAIDOKU_GITHUB_TOKEN"

// 周辺情報: 行を変更した PR の履歴を、取得の実装（sourcefetcher/git）が WorkDir/repositories に作るクローンの
// git log -L から読む。トークンがあれば、GitHub の GraphQL の API で PR の本文を引いて KEP を添える。
//
// GitHub の blame で最後の1件だけを引く github.Source は、PR の履歴を返せないので、取得元としては登録しない
// （KEP を引く役として使う）。
func init() {
	lineInfoSources.Register(gitlineinfo.Name, func(env Env) (port.LineInfoSource, error) {
		cfg := gitlineinfo.Config{CacheDir: filepath.Join(env.WorkDir, "repositories")}
		if token := os.Getenv(GitHubTokenEnv); token != "" {
			details, err := github.New(github.Config{Token: token})
			if err != nil {
				return nil, err
			}
			cfg.Details = details
		}
		return gitlineinfo.New(cfg)
	})
}
