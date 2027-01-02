package git

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gitrepo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// このファイルは、リモートのブランチとタグの名前とハッシュだけを聞く処理。取り込むより速く（kubernetes で 0.2 秒ほど）、クローンが
// なくても使える（docs/decisions/0039-release-list-and-default.md）。

// remoteRefsTimeout は、リモートの答えを待つ時間。つながらないときに、手元にあるリリースのタグでの起動を長く待たせないため。
const remoteRefsTimeout = 15 * time.Second

// Tags は、location のリポジトリのタグと、その指すコミットを、名前の順に返す。クローンは使わず、取り込みもしない。リポジトリが
// 存在しなければ domain.ErrNotFound を返す。
func (f *Fetcher) Tags(ctx context.Context, location string) ([]domain.SourceTag, error) {
	if err := gitrepo.CheckArg("location", location); err != nil {
		return nil, err
	}
	refs, err := gitrepo.RemoteRefs(ctx, location)
	if err != nil {
		if gitrepo.IsMissingRepository(err) {
			err = errors.Join(domain.ErrNotFound, err)
		}
		return nil, fmt.Errorf("git source fetcher: list the tags of %s: %w", gitrepo.MaskURLs(location), err)
	}
	return tagsOf(refs), nil
}

// tagsOf は、refs（gitrepo.RemoteRefs の表）のタグを、名前の順に並べる。
func tagsOf(refs map[string]string) []domain.SourceTag {
	var tags []domain.SourceTag
	for ref, hash := range refs {
		name, ok := strings.CutPrefix(ref, "refs/tags/")
		if !ok || strings.HasSuffix(name, "^{}") {
			continue
		}
		tags = append(tags, domain.SourceTag{Name: name, Commit: cmp.Or(refs[ref+"^{}"], hash)})
	}
	slices.SortFunc(tags, func(a, b domain.SourceTag) int { return strings.Compare(a.Name, b.Name) })
	return tags
}

// upToDate は、クローン dir だけで spec を解決してよいかを返す。よいのは、次のどれか。
//   - 省略していないコミットのハッシュで、そのコミットが手元にある。リモートには聞かない。
//   - spec の名前のブランチかタグが、リモートと手元で同じものを指している。
//   - リリースのタグが手元にあり、リモートに聞けなかった。リリースのタグは動かさない約束なので、手元のものを使う
//     （domain.SourceSpec.Fixed）。ブランチは古いことがあるので、取り込みに進み、つながらないエラーを出す。
//
// remote は、リモートのブランチとタグ。聞かなかったか、聞けなかったら nil。
func (f *Fetcher) upToDate(ctx context.Context, spec domain.SourceSpec, location, dir string) (current bool, remote map[string]string) {
	if !isDir(dir) {
		return false, nil
	}
	_, err := revParse(ctx, dir, spec.Ref)
	have := err == nil && spec.Fixed()
	if have && gitrepo.IsCommitHash(spec.Ref) {
		return true, nil
	}
	local, err := gitrepo.LocalRefs(ctx, dir)
	if err != nil {
		return false, nil
	}
	remote, err = f.askRemote(ctx, location)
	if err != nil {
		return have && !gitrepo.IsMissingRepository(err), nil
	}
	return sameRefs(spec.Ref, local, remote), remote
}

// askRemote は、リモートのブランチとタグを聞く。動かすコマンドと、失敗したときの理由を、f.output に渡す。
func (f *Fetcher) askRemote(ctx context.Context, location string) (map[string]string, error) {
	asking, cancel := context.WithTimeout(ctx, remoteRefsTimeout)
	defer cancel()
	f.running("ls-remote", location)
	refs, err := gitrepo.RemoteRefs(asking, location)
	if err != nil {
		f.output(domain.CommandOutput{Text: err.Error()})
	}
	return refs, err
}

// refNames は、ref という名前で指しうるブランチとタグの名前（gitrevisions の決まり）。
func refNames(ref string) []string {
	return []string{ref, "refs/" + ref, "refs/tags/" + ref, "refs/heads/" + ref}
}

// sameRefs は、ref という名前で指しうるブランチとタグ（refNames）が1つ以上あり、local と remote でどれも同じかを返す。
// 名前でない書き方（省略したハッシュ、v1.36.0~1 など）は、どれにも当たらないので false になる。
func sameRefs(ref string, local, remote map[string]string) bool {
	found := false
	for _, name := range refNames(ref) {
		if local[name] != remote[name] {
			return false
		}
		found = found || local[name] != ""
	}
	return found
}
