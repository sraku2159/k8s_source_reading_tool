package github

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// ErrRejected は、GitHub がトークンを受け付けなかったこと（401）。
var ErrRejected = errors.New("github: the token was rejected (401)")

// Viewer は、トークンを試して分かったこと。
type Viewer struct {
	// Login は、トークンのユーザーの名前。
	Login string
	// Scopes は、classic のトークンに付いている scope。scope のない形のトークン（fine-grained など）では空。
	Scopes []string
}

// scopesHeader は、トークンの scope を返すヘッダー（https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/scopes-for-oauth-apps）。
const scopesHeader = "X-OAuth-Scopes"

// checkQuery は、トークンのユーザーと、KEP を調べるのに読む2つの公開のリポジトリを読めるか。
const checkQuery = `query { viewer { login }
  kubernetes: repository(owner: "kubernetes", name: "kubernetes") { id }
  enhancements: repository(owner: "kubernetes", name: "enhancements") { id } }`

// Check は、トークンで、KEP を調べるのに要るものを読めるかを試す。GitHub が受け付けなければ ErrRejected を返す。
func (s *Source) Check(ctx context.Context) (Viewer, error) {
	if s.token == "" {
		return Viewer{}, ErrNoToken
	}
	raw, header, err := s.post(ctx, checkQuery, nil)
	if err != nil {
		return Viewer{}, err
	}
	var data struct{ Viewer struct{ Login string } }
	if err := decodeGraphQL(raw, &data, false); err != nil {
		return Viewer{}, err
	}
	return Viewer{Login: data.Viewer.Login, Scopes: scopesOf(header)}, nil
}

// scopesOf は、応答のヘッダーから、トークンの scope を読む。
func scopesOf(h http.Header) []string {
	var out []string
	for s := range strings.SplitSeq(h.Get(scopesHeader), ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}
