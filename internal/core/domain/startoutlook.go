package domain

import (
	"regexp"
	"slices"
)

// このファイルは、起動の前の確認（docs/decisions/0036-dynamic-capabilities.md の「画面の流れ」の2、#842）で出す見込みを、
// 分かっている値だけから決める。ソースの取り出しもネットワークの読み取りもしない。

// BuildOutlook は、起動すると、コンポーネントをビルドするかの見込み。
type BuildOutlook string

const (
	// BuildNeeded は、ビルドすること。
	BuildNeeded BuildOutlook = "build"
	// BuildReused は、前のビルドの結果を使うこと。
	BuildReused BuildOutlook = "reuse"
	// BuildUndecided は、起動してソースを調べるまで決まらないこと。
	BuildUndecided BuildOutlook = "undecided"
)

// BuildReason は、BuildOutlook の理由。
type BuildReason string

const (
	// BuildReasonFirst は、このバックエンドが、まだ一度もビルドしていないこと（BuildNeeded）。
	BuildReasonFirst BuildReason = "first"
	// BuildReasonChanged は、参照先の指定が前のビルドと違うこと（BuildNeeded）。
	BuildReasonChanged BuildReason = "changed"
	// BuildReasonEdited は、前のビルドに書き換えを重ねていて、起動すると元のソースに戻すこと（BuildNeeded）。
	BuildReasonEdited BuildReason = "edited"
	// BuildReasonFailed は、最後のビルドが成功していないこと（BuildNeeded）。
	BuildReasonFailed BuildReason = "failed"
	// BuildReasonWorkingTree は、作業ツリーは中身が変わりうるので、いつもビルドすること（BuildNeeded）。
	BuildReasonWorkingTree BuildReason = "working-tree"
	// BuildReasonSame は、前のビルドと同じ参照先であること（BuildReused）。
	BuildReasonSame BuildReason = "same"
	// BuildReasonMoving は、指定の指すコミットを、起動のときに調べるまで分からないこと（BuildUndecided）。
	BuildReasonMoving BuildReason = "moving"
	// BuildReasonFollows は、参照先が、これから取り出すほかのソースの依存の情報で決まること（BuildUndecided）。
	BuildReasonFollows BuildReason = "follows"
)

// PlannedReference は、起動するときに使う参照先の指定。
type PlannedReference struct {
	Spec SourceSpec
	// Known は、Spec が決まっていること。false なら、ほかのソースの依存の情報を読むまで決まらない。
	Known bool
}

// LastBuild は、コンポーネントの最後のビルド。
type LastBuild struct {
	// Source は、最後に成功したビルドのソース。まだなければ nil。
	Source *BuildSource
	// Phase は、最後のビルドの段階。
	Phase BuildPhase
}

// OutlookBuild は、参照先 planned で起動すると、最後のビルドが last のコンポーネントをビルドするかを見込む。ビルドの
// 方法の定義の変更は見ない（変えていれば、BuildReused でもビルドする。BuildPlan.SameBuild）。
func OutlookBuild(planned PlannedReference, last LastBuild) (BuildOutlook, BuildReason) {
	switch {
	case last.Source == nil:
		return BuildNeeded, BuildReasonFirst
	case !planned.Known:
		return BuildUndecided, BuildReasonFollows
	case planned.Spec.WorkingTree:
		return BuildNeeded, BuildReasonWorkingTree
	}
	same, known := planned.Spec.PointsAt(last.Source.Resolved)
	switch {
	case known && !same:
		return BuildNeeded, BuildReasonChanged
	case last.Source.Edit != "":
		return BuildNeeded, BuildReasonEdited
	case last.Phase != BuildSucceeded:
		return BuildNeeded, BuildReasonFailed
	case !known:
		return BuildUndecided, BuildReasonMoving
	default:
		return BuildReused, BuildReasonSame
	}
}

// commitHash は、省略していないコミットのハッシュの形（SHA-1 か SHA-256）。
var commitHash = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// Fixed は、s の指すコミットが、時間がたっても変わらないか（リリースのタグか、省略していないコミットのハッシュ）を返す。
func (s SourceSpec) Fixed() bool {
	_, tag := KubeVersionOfTag(s.Ref)
	return !s.WorkingTree && (tag || commitHash.MatchString(s.Ref))
}

// PointsAt は、参照先の指定 s が、前に解決した r と同じコミットを指すかを、解決し直さずに決める。known が false なら、
// 解決するまで分からない（ブランチは進んでいることがあり、違う書き方が同じコミットを指すこともある）。リリースのタグは
// 動かず、違うタグは違うコミットを指すとみなす。作業ツリーは、中身が変わりうるので同じとはみなさない。
func (s SourceSpec) PointsAt(r ResolvedSource) (same, known bool) {
	_, tag := KubeVersionOfTag(s.Ref)
	_, wasTag := KubeVersionOfTag(r.Spec.Ref)
	switch {
	case s.WorkingTree || r.WorkTree != "":
		return false, true
	case commitHash.MatchString(s.Ref):
		return s.Ref == r.Commit, true
	case tag && wasTag && s.Location == r.Spec.Location:
		return s.Ref == r.Spec.Ref, true
	default:
		return false, false
	}
}

// DataOrder は、保存したデータに書いたバージョンと、これから開くバージョンの前後。
type DataOrder string

const (
	// DataOlder は、書いたバージョンより古いバージョンで開くこと。新しいバージョンの書いた形式を読めず、失敗することがある。
	DataOlder DataOrder = "older"
	// DataNotOlder は、書いたバージョンと同じか、それより新しいバージョンで開くこと。
	DataNotOlder DataOrder = "not-older"
	// DataOrderUnknown は、どちらかのバージョンが分からず、比べられないこと。
	DataOrderUnknown DataOrder = "unknown"
)

// CompareData は、writers が書いたデータを planned で開くときの前後を、リリースのタグのマイナーバージョンで決める。newest は、
// writers のうちいちばん新しいもの。タグでないものが混ざって決まらなければ、比べられない原因の、タグでないもののうち最後に
// 起動したものにする。writers は空でないこと。
func CompareData(writers []DataWriter, planned PlannedReference) (newest DataWriter, order DataOrder) {
	var top KubeVersion
	var untagged *DataWriter
	for _, w := range writers {
		v, ok := KubeVersionOfTag(w.Ref)
		switch {
		case !ok:
			untagged = &w
		case newest.Commit == "" || !v.before(top):
			newest, top = w, v
		}
	}
	version, tagged := KubeVersionOfTag(planned.Spec.Ref)
	switch {
	case planned.Known && tagged && newest.Commit != "" && version.before(top):
		return newest, DataOlder
	case untagged != nil:
		return *untagged, DataOrderUnknown
	case !planned.Known || !tagged:
		return newest, DataOrderUnknown
	default:
		return newest, DataNotOlder
	}
}

// WritersOf は、ソース source の書いたものだけを、h の順のまま返す。
func (h DataHistory) WritersOf(source SourceName) []DataWriter {
	return slices.DeleteFunc(slices.Clone(h.Writers), func(w DataWriter) bool { return w.Source != source })
}
