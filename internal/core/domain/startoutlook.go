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
	// BuildReasonMoving は、同じ指定でも、ブランチのように指すコミットが変わりうること（BuildUndecided）。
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
	case last.Source.Resolved.Spec != planned.Spec:
		return BuildNeeded, BuildReasonChanged
	case last.Source.Edit != "":
		return BuildNeeded, BuildReasonEdited
	case last.Phase != BuildSucceeded:
		return BuildNeeded, BuildReasonFailed
	case !planned.Spec.Fixed():
		return BuildUndecided, BuildReasonMoving
	default:
		return BuildReused, BuildReasonSame
	}
}

// commitHash は、省略していないコミットのハッシュの形（SHA-1 か SHA-256）。
var commitHash = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// Fixed は、参照先の指定が、いつも同じコミットを指すとみなせるか（リリースのタグか、コミットのハッシュ）を返す。
func (s SourceSpec) Fixed() bool {
	if s.WorkingTree {
		return false
	}
	_, tag := KubeVersionOfTag(s.Ref)
	return tag || commitHash.MatchString(s.Ref)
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
// writers のうちいちばん新しいもの（タグでないものが混ざれば、最後に起動したもの）。writers は空でないこと。
func CompareData(writers []DataWriter, planned PlannedReference) (newest DataWriter, order DataOrder) {
	var top KubeVersion
	comparable := true
	for _, w := range writers {
		v, ok := KubeVersionOfTag(w.Ref)
		switch {
		case !ok:
			comparable = false
		case newest.Commit == "" || !v.before(top):
			newest, top = w, v
		}
	}
	version, tagged := KubeVersionOfTag(planned.Spec.Ref)
	switch {
	case planned.Known && tagged && newest.Commit != "" && version.before(top):
		return newest, DataOlder
	case !comparable:
		return writers[len(writers)-1], DataOrderUnknown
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
