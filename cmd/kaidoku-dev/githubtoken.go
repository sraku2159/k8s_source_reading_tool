package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/lineinfosource/github"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/secretfile"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// GitHubTokenEnv は、周辺情報の取得に使う GitHub のトークンを渡す環境変数。画面の「ツールの設定」で保存したトークンより優先する
// （docs/decisions/0040-tool-settings.md）。空でも行の PR の履歴は git から取れ、KEP だけが付かない。公開のリポジトリを読むだけ
// なので、トークンに権限は要らない。
const GitHubTokenEnv = "KAIDOKU_GITHUB_TOKEN"

// takeEnv は、環境変数 name の値を返し、このプロセスの環境から消す。あとで起動する子プロセス（コンポーネント、git、gopls など）に
// トークンを渡さないため。
func takeEnv(name string) (string, error) {
	value := os.Getenv(name)
	if err := os.Unsetenv(name); err != nil {
		return "", fmt.Errorf("remove %s from the environment: %w", name, err)
	}
	return value, nil
}

// newGitHubToken は、GitHub のトークンの設定を組み立てる。画面で保存したトークンは opts.secretDir に残す。endpoint は GitHub の
// GraphQL の API の URL で、空なら github.com。
func newGitHubToken(opts options, log *slog.Logger) (*usecase.AccessToken, error) {
	fromEnv, err := takeEnv(GitHubTokenEnv)
	if err != nil {
		return nil, err
	}
	dir := opts.secretDir
	if dir == "" {
		dir = filepath.Join(opts.workDir, "secrets")
	}
	token, err := usecase.NewAccessToken(usecase.AccessTokenConfig{
		FromEnv: fromEnv,
		Store:   secretfile.File(filepath.Join(dir, "github-token")),
		Check:   checkGitHubToken(opts.gitHubEndpoint),
	})
	if err != nil {
		return nil, err
	}
	if problem := token.Status().Problem; problem != nil {
		log.Warn("the saved GitHub token cannot be read; save it again on the settings page", "error", problem)
	}
	return token, nil
}

// checkGitHubToken は、トークンを GitHub に試す関数（usecase.AccessTokenConfig.Check）を返す。
func checkGitHubToken(endpoint string) func(ctx context.Context, token string) (usecase.AccessTokenOwner, error) {
	return func(ctx context.Context, token string) (usecase.AccessTokenOwner, error) {
		s, err := github.New(github.Config{Token: token, Endpoint: endpoint})
		if err != nil {
			return usecase.AccessTokenOwner{}, err
		}
		v, err := s.Check(ctx)
		if errors.Is(err, github.ErrRejected) {
			return usecase.AccessTokenOwner{}, fmt.Errorf("%w: %w", usecase.ErrTokenRejected, err)
		}
		if err != nil {
			return usecase.AccessTokenOwner{}, err
		}
		return usecase.AccessTokenOwner{Login: v.Login, Scopes: v.Scopes}, nil
	}
}
