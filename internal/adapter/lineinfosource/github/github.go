// Package github は port.LineInfoSource の実装。GitHub の GraphQL API で、ソースコードの1行を最後に変更した
// コミットと、そのコミットを入れた PR を引き、PR の本文に書かれた KEP へのリンクを添える。
//
//   - 行を変更したコミットは GraphQL の blame で引く（https://docs.github.com/en/graphql/reference/objects#blame）。
//     REST の API には blame がない。blame は最後の変更だけを返すので、行の変更の履歴は1件（最後に変更した PR）になる。
//   - PR は、そのコミットの associatedPullRequests のうち、同じリポジトリにマージされたもの
//     （https://docs.github.com/en/graphql/reference/objects#commit）。
//   - 行の変更の履歴（さかのぼった PR）は git から読む実装（lineinfosource/git）が返す。この型の PullRequests は、
//     その実装が、履歴の PR の本文に書かれた KEP を添えるのに使う。
//   - KEP は、PR の本文（HTML のコメントを除く）にある kubernetes/enhancements の issue、kep.k8s.io、keps/ の下の
//     ディレクトリへのリンクから番号を取る。KEP の番号は、KEP を追う enhancements の issue の番号と同じ
//     （https://github.com/kubernetes/enhancements/blob/master/keps/README.md）。題名はその issue から引く。
//
// GraphQL の API はトークンなしでは使えない。トークンは設定（Config.Token）から渡し、ログ、エラー、返す値に含めない。
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "github"

// DefaultEndpoint は GitHub の GraphQL API の URL。
const DefaultEndpoint = "https://api.github.com/graphql"

const (
	// maxResponseBytes は、GraphQL の応答として読む大きさの上限。大きなファイルの blame でも数 MB に収まる。
	maxResponseBytes = 32 << 20
	// maxPullRequests は、1つのコミットについて引く PR の数。
	maxPullRequests = 5
	// MaxPullRequests は、PullRequests が1回に引く PR の数の上限。1回の問い合わせに収める。
	MaxPullRequests = 30
	// maxKEPs は、1つの行について題名を引く KEP の数の上限。本文に並ぶリンクが多すぎるときに問い合わせを抑える。
	maxKEPs = 20
	// maxKEPNumber は、KEP の番号として受け取る上限。GraphQL の Int（32 ビット）に収め、長い数字の並びを番号と取り違えない。
	maxKEPNumber = 1_000_000
)

// Config は Source の設定。
type Config struct {
	// Token は GitHub のトークン。空なら ForLine はトークンがないことを示すエラーを返す。
	Token string
	// Endpoint は GraphQL の API の URL。空なら DefaultEndpoint。テストで偽のサーバーに向けるのに使う。
	Endpoint string
	// Client は HTTP のクライアント。nil なら 30 秒で打ち切るクライアント。
	Client *http.Client
}

// Source は port.LineInfoSource を GitHub の GraphQL API で満たす。
type Source struct {
	token    string
	endpoint string
	client   *http.Client
}

var _ port.LineInfoSource = (*Source)(nil)

// ErrNoToken は、トークンが設定されていないときに ForLine が返すエラー。
var ErrNoToken = errors.New("github: no token is configured (the GraphQL API needs one)")

// New は Source を作る。
func New(cfg Config) (*Source, error) {
	endpoint := cfg.Endpoint
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || !(u.Scheme == "https" || u.Scheme == "http" && isLoopback(u.Hostname())) {
		// トークンを平文で送らないよう、http はテストの偽のサーバー（ループバック）にだけ許す。
		return nil, fmt.Errorf("github: invalid endpoint %q (use https, or http only on a loopback address)", endpoint)
	}
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	return &Source{token: cfg.Token, endpoint: endpoint, client: client}, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// ForLine は port.LineInfoSource を満たす。src.RemoteURL は GitHub のリポジトリ（https://github.com/<owner>/<repo>）、
// src.Commit はそのリポジトリのコミットであること。line は 1 から数える。
func (s *Source) ForLine(ctx context.Context, src domain.ResolvedSource, path string, line int) (domain.LineInfo, error) {
	p, err := domain.CleanRepoPath(path)
	if err != nil {
		return domain.LineInfo{}, err
	}
	if line < 1 {
		return domain.LineInfo{}, fmt.Errorf("%w: line %d", domain.ErrInvalidArgument, line)
	}
	owner, repo, err := parseRepo(src.RemoteURL)
	if err != nil {
		return domain.LineInfo{}, err
	}
	if src.Commit == "" {
		return domain.LineInfo{}, fmt.Errorf("%w: no commit", domain.ErrInvalidArgument)
	}
	if s.token == "" {
		return domain.LineInfo{}, ErrNoToken
	}

	r, err := s.blame(ctx, owner, repo, src.Commit, p, line)
	if err != nil {
		return domain.LineInfo{}, err
	}
	prs, err := s.mergedPullRequests(ctx, owner, repo, r.Commit.AssociatedPullRequests.Nodes)
	if err != nil {
		return domain.LineInfo{}, err
	}
	return domain.LineInfo{PullRequests: prs}, nil
}

// PullRequests は、owner/repo（remote は GitHub のリポジトリの URL）の PR を番号で引き、マージ済みのものを、
// 本文に書かれた KEP を添えて番号から引ける表で返す。存在しない番号とマージされていない PR は表に入れない。
// 行の変更の履歴を git から読む実装（lineinfosource/git）が、PR の本文の KEP を添えるのに使う。
// numbers は先頭の MaxPullRequests 件だけを引く。
func (s *Source) PullRequests(ctx context.Context, remote string, numbers []int) (map[int]domain.PullRequest, error) {
	owner, repo, err := parseRepo(remote)
	if err != nil {
		return nil, err
	}
	if s.token == "" {
		return nil, ErrNoToken
	}
	var uniq []int
	for _, n := range numbers {
		if n > 0 && n < maxKEPNumber && !slices.Contains(uniq, n) {
			uniq = append(uniq, n)
		}
	}
	if len(uniq) > MaxPullRequests {
		uniq = uniq[:MaxPullRequests]
	}
	out := map[int]domain.PullRequest{}
	if len(uniq) == 0 {
		return out, nil
	}
	var b strings.Builder
	b.WriteString(`query($owner: String!, $repo: String!) { repository(owner: $owner, name: $repo) {`)
	for _, n := range uniq {
		fmt.Fprintf(&b, " p%d: pullRequest(number: %d) { number title url state mergedAt body }", n, n)
	}
	b.WriteString(" } }")
	var data struct {
		Repository map[string]*prNode
	}
	// 番号の PR がなければ（issue の番号など）、その別名だけが null になり、NOT_FOUND のエラーが付く。
	if err := s.query(ctx, b.String(), map[string]any{"owner": owner, "repo": repo}, &data, true); err != nil {
		return nil, err
	}
	var nodes []prNode
	for _, n := range uniq {
		if v := data.Repository["p"+strconv.Itoa(n)]; v != nil && v.Number == n {
			nodes = append(nodes, *v)
		}
	}
	prs, err := s.mergedPullRequests(ctx, owner, repo, nodes)
	if err != nil {
		return nil, err
	}
	for _, pr := range prs {
		out[pr.Number] = pr
	}
	return out, nil
}

// mergedPullRequests は、GraphQL の PR のうち owner/repo にマージされたものを、本文に書かれた KEP（題名付き）を
// 添えて、並びを保って返す。
func (s *Source) mergedPullRequests(ctx context.Context, owner, repo string, nodes []prNode) ([]domain.PullRequest, error) {
	prefix := strings.ToLower(fmt.Sprintf("https://github.com/%s/%s/pull/", owner, repo))
	var prs []domain.PullRequest
	var kepNumbers []int
	for _, n := range nodes {
		if n.State != "MERGED" || n.MergedAt == nil || n.Number <= 0 || !strings.HasPrefix(strings.ToLower(n.URL), prefix) {
			continue
		}
		pr := domain.PullRequest{Number: n.Number, Title: n.Title, URL: n.URL, MergedAt: n.MergedAt.UTC()}
		for _, k := range kepsIn(n.Body) {
			pr.KEPs = append(pr.KEPs, domain.KEP{Number: k, URL: kepURL(k)})
			if !slices.Contains(kepNumbers, k) {
				kepNumbers = append(kepNumbers, k)
			}
		}
		prs = append(prs, pr)
	}
	if len(kepNumbers) > 0 {
		titles, err := s.kepTitles(ctx, kepNumbers)
		if err != nil {
			return nil, err
		}
		for i := range prs {
			for j := range prs[i].KEPs {
				prs[i].KEPs[j].Title = titles[prs[i].KEPs[j].Number]
			}
		}
	}
	return prs, nil
}

// parseRepo は、リモートの URL から GitHub のオーナーとリポジトリを取る。
func parseRepo(remote string) (owner, repo string, err error) {
	rest, ok := strings.CutPrefix(remote, "https://github.com/")
	if !ok {
		rest, ok = strings.CutPrefix(remote, "git@github.com:")
	}
	rest = strings.TrimSuffix(strings.TrimSuffix(rest, "/"), ".git")
	parts := strings.Split(rest, "/")
	if !ok || len(parts) != 2 || !validName.MatchString(parts[0]) || !validName.MatchString(parts[1]) {
		return "", "", fmt.Errorf("%w: %q is not a GitHub repository URL", domain.ErrInvalidArgument, remote)
	}
	return parts[0], parts[1], nil
}

var validName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

const blameQuery = `query($owner: String!, $repo: String!, $commit: String!, $path: String!, $prs: Int!) {
  repository(owner: $owner, name: $repo) {
    object(expression: $commit) {
      ... on Commit {
        blame(path: $path) {
          ranges {
            startingLine
            endingLine
            commit {
              oid
              associatedPullRequests(first: $prs) {
                nodes { number title url state mergedAt body }
              }
            }
          }
        }
      }
    }
  }
}`

// prNode は GraphQL の PullRequest のうち読む部分。
type prNode struct {
	Number   int
	Title    string
	URL      string
	State    string
	MergedAt *time.Time
	Body     string
}

type blameRange struct {
	StartingLine int
	EndingLine   int
	Commit       struct {
		OID                    string
		AssociatedPullRequests struct {
			Nodes []prNode
		}
	}
}

// blame は、commit の path の line 行を含む blame の範囲を返す。
func (s *Source) blame(ctx context.Context, owner, repo, commit, path string, line int) (blameRange, error) {
	var data struct {
		Repository *struct {
			Object *struct {
				Blame *struct{ Ranges []blameRange }
			}
		}
	}
	vars := map[string]any{"owner": owner, "repo": repo, "commit": commit, "path": path, "prs": maxPullRequests}
	if err := s.query(ctx, blameQuery, vars, &data, false); err != nil {
		return blameRange{}, err
	}
	where := fmt.Sprintf("%s/%s@%s:%s", owner, repo, commit, path)
	if data.Repository == nil || data.Repository.Object == nil {
		return blameRange{}, fmt.Errorf("%w: %s", domain.ErrNotFound, where)
	}
	if data.Repository.Object.Blame == nil {
		return blameRange{}, fmt.Errorf("%w: %s is not a file of a commit", domain.ErrNotFound, where)
	}
	for _, r := range data.Repository.Object.Blame.Ranges {
		if r.StartingLine <= line && line <= r.EndingLine {
			return r, nil
		}
	}
	return blameRange{}, fmt.Errorf("%w: line %d of %s", domain.ErrNotFound, line, where)
}

// kepTitles は、KEP の番号から、enhancements の issue の題名を引く。issue がない番号は表に入れない。
func (s *Source) kepTitles(ctx context.Context, numbers []int) (map[int]string, error) {
	if len(numbers) > maxKEPs {
		numbers = numbers[:maxKEPs]
	}
	var b strings.Builder
	b.WriteString(`query { repository(owner: "kubernetes", name: "enhancements") {`)
	for _, n := range numbers {
		fmt.Fprintf(&b, " k%d: issue(number: %d) { title }", n, n)
	}
	b.WriteString(" } }")
	var data struct {
		Repository map[string]*struct{ Title string }
	}
	// 番号の issue がなければ（PR の番号など）、その別名だけが null になり、NOT_FOUND のエラーが付く。
	if err := s.query(ctx, b.String(), nil, &data, true); err != nil {
		return nil, err
	}
	titles := map[int]string{}
	for alias, v := range data.Repository {
		n, err := strconv.Atoi(strings.TrimPrefix(alias, "k"))
		if err != nil || v == nil {
			continue
		}
		titles[n] = v.Title
	}
	return titles, nil
}

type graphQLError struct {
	Type    string
	Message string
}

// query は GraphQL の問い合わせを送り、data を out に読む。NOT_FOUND のエラーは、ignoreNotFound なら無視し、
// そうでなければ domain.ErrNotFound にする。
func (s *Source) query(ctx context.Context, q string, vars map[string]any, out any, ignoreNotFound bool) error {
	raw, err := s.post(ctx, q, vars)
	if err != nil {
		return err
	}
	return decodeGraphQL(raw, out, ignoreNotFound)
}

// post は GraphQL の問い合わせを送り、ステータスが 200 の応答の本文を返す。本文は maxResponseBytes までしか読まない。
func (s *Source) post(ctx context.Context, q string, vars map[string]any) ([]byte, error) {
	body, err := json.Marshal(map[string]any{"query": q, "variables": vars})
	if err != nil {
		return nil, fmt.Errorf("github: encode query: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("github: %w", err)
	}
	req.Header.Set("Authorization", "bearer "+s.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "kaidoku-dev")
	resp, err := s.client.Do(req)
	if err != nil {
		// url.Error は URL を含むが、トークンはヘッダーにあるので含まない。
		return nil, fmt.Errorf("github: request: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("github: read response: %w", err)
	}
	if len(raw) > maxResponseBytes {
		return nil, fmt.Errorf("github: response is larger than %d bytes", maxResponseBytes)
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, errors.New("github: the token was rejected (401)")
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("github: unexpected status %d", resp.StatusCode)
	}
	return raw, nil
}

// decodeGraphQL は、GraphQL の応答の本文 raw から data を out に読む。errors のうち NOT_FOUND は、ignoreNotFound なら
// 無視し、そうでなければ domain.ErrNotFound にする。それ以外のエラーが1つでもあれば、NOT_FOUND より先に返す。
func decodeGraphQL(raw []byte, out any, ignoreNotFound bool) error {
	var env struct {
		Data   json.RawMessage
		Errors []graphQLError
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("github: decode response: %w", err)
	}
	notFound, other := splitNotFound(env.Errors)
	if len(other) > 0 {
		return fmt.Errorf("github: GraphQL errors: %s", strings.Join(other, "; "))
	}
	if len(notFound) > 0 && !ignoreNotFound {
		return fmt.Errorf("%w: %s", domain.ErrNotFound, strings.Join(notFound, "; "))
	}
	if len(env.Data) == 0 || string(env.Data) == "null" {
		return errors.New("github: response has no data")
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return fmt.Errorf("github: decode data: %w", err)
	}
	return nil
}

// splitNotFound は、GraphQL のエラーの文言を、NOT_FOUND とそれ以外に分けて、現れた順に返す。
func splitNotFound(errs []graphQLError) (notFound, other []string) {
	for _, e := range errs {
		if e.Type == "NOT_FOUND" {
			notFound = append(notFound, e.Message)
		} else {
			other = append(other, e.Message)
		}
	}
	return notFound, other
}

// kepLink は、PR の本文にある KEP へのリンク。番号は、名前の付いたグループのどれか1つに入る。
var kepLink = regexp.MustCompile(`(?i)(?:https?://)?(?:` +
	`github\.com/kubernetes/enhancements/issues/(?P<issue>\d+)` +
	`|kep\.k8s\.io/(?P<short>\d+)` +
	`|github\.com/kubernetes/enhancements/(?:tree|blob)/[^/\s)]+/keps/[^/\s)]+/(?P<dir>\d+)-)`)

var htmlComment = regexp.MustCompile(`(?s)<!--.*?-->`)

// kepsIn は、PR の本文に書かれた KEP の番号を、現れた順に重複なく返す。PR のテンプレートの説明（HTML のコメント）は除く。
func kepsIn(body string) []int {
	body = htmlComment.ReplaceAllString(body, "")
	var out []int
	for _, m := range kepLink.FindAllStringSubmatch(body, -1) {
		for i := 1; i < len(m); i++ {
			if m[i] == "" {
				continue
			}
			n, err := strconv.Atoi(m[i])
			if err == nil && n > 0 && n < maxKEPNumber && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}

// kepURL は、KEP を追う enhancements の issue の URL。
func kepURL(n int) string {
	return fmt.Sprintf("https://github.com/kubernetes/enhancements/issues/%d", n)
}
