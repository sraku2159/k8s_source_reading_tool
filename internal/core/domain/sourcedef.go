package domain

import (
	"fmt"
	"strings"
)

// SourceName は、コンポーネントがビルドに使うソースコードの名前（例: kubernetes、etcd）。
// 同じソースを指すコンポーネントは、コンポーネントごとの指定（SourcePins.Components）がなければ、同じ参照先のソースコード
// からビルドする。
type SourceName string

// SourcePins は、起動するときの参照先の指定。ゼロ値は指定なし（どのソースも定義のデフォルトに従う）。
type SourcePins struct {
	// Sources は、ソースの名前ごとの参照先。そのソースを使うすべてのコンポーネントと、そのソースに従うソースに効く。
	Sources map[SourceName]SourceSpec
	// Components は、コンポーネントの名前ごとの参照先。そのコンポーネントだけを、定義の Source（取得元とビルドの方法は同じ）の
	// 別の参照先からビルドする（docs/decisions/0036-dynamic-capabilities.md の「バージョンを混ぜる・失敗を見る」）。
	// 指定のないコンポーネントと、依存に従うソース（DependencyRule）の参照先は変えない。
	Components map[ComponentName]SourceSpec
}

// SourceDefinition は、ソースコードの取得元と、参照先の決め方のデフォルト（要件の「クラスタの起動と設定」）。
// 参照先は、起動するときに指定（SourceSpec）があればそれを使い、なければ次の順に決める。
//   - Follow があれば、依存に従う（DependencyRule）。
//   - Default.Location があれば、Default を使う。
//   - どちらもなければ、起動するときに指定する必要がある。
type SourceDefinition struct {
	Name SourceName
	// Default は、決め方が「指定」のときのデフォルトの参照先。Follow と両方は持たない。
	Default SourceSpec
	// LatestRelease は、Default.Ref の代わりに、最新の正式リリースを使うこと（WithLatest）。
	LatestRelease bool
	// Checked は、このツールの定義を確かめたバージョンの範囲。ゼロ値なら、範囲を決めていない。
	Checked CheckedVersions
	// Follow は、依存に従うときの規則。
	Follow *DependencyRule
}

// DependencyRule は、依存元のソースコードにある依存の情報からバージョンを読み、そのバージョンを参照先にする規則。
// 例: etcd は、kubernetes の build/dependencies.yaml の etcd のバージョン（3.6.8）に RefPrefix の v を付けた
// タグ（v3.6.8）を、Location のリポジトリから取り出す。
type DependencyRule struct {
	// From は依存元のソース。From を先に解決し、そのソースコードから依存の情報を読む。
	From SourceName
	// Reader は、依存の情報の読み方（port.DependencyReader）の名前。
	Reader string
	// Name は、依存の情報の中での名前（例: etcd）。
	Name string
	// Location は、読んだバージョンのソースコードを取り出すリポジトリ（SourceSpec.Location）。
	Location string
	// RefPrefix は、読んだバージョンの前に付けて参照先にする文字（例: v）。
	RefPrefix string
}

// Spec は、依存の情報から読んだバージョン version を参照先にしたものを返す。
func (r DependencyRule) Spec(version string) SourceSpec {
	return SourceSpec{Location: r.Location, Ref: r.RefPrefix + version}
}

// DependencyVersion は、依存の情報から読んだバージョンと、その場所（参照先の根拠）。
type DependencyVersion struct {
	// Name は依存の情報の中での名前、Version は読んだバージョン。
	Name    string
	Version string
	// File は依存の情報のファイル（依存元のリポジトリからの相対パス）、Line はバージョンを書いた行（1から数える）。
	File string
	Line int
}

// SourceRule は、ソースの参照先をどう決めたか。
type SourceRule string

const (
	// SourcePinned は、起動するときの指定か、定義の Default を使ったこと。
	SourcePinned SourceRule = "pinned"
	// SourceComponentPinned は、起動するときにそのコンポーネントだけに指定した参照先を使ったこと（SourcePins.Components）。
	SourceComponentPinned SourceRule = "component-pinned"
	// SourceFollowed は、依存に従ったこと。
	SourceFollowed SourceRule = "followed"
)

// DependencyEvidence は、依存の情報から読んだ参照先と、使った参照先との比較。
type DependencyEvidence struct {
	// From は依存元のソース、FromCommit は依存の情報を読んだ依存元のコミット。
	From       SourceName
	FromCommit string
	Version    DependencyVersion
	// Expected は、依存に従ったときの参照先。
	Expected SourceSpec
	// ExpectedCommit は Expected を解決したコミット。解決できなければ空で、理由を CheckError に書く。
	ExpectedCommit string
	// Differs は、使った参照先のコミットが ExpectedCommit と違うこと（要件の「指定で依存の情報と違うバージョンを
	// 使っているときは、その違いを表示します」）。コミットで比べるので、タグとコミットのハッシュのように書き方が
	// 違っても、同じコミットなら false。比べられなかったときも false で、CheckError に理由を書く。
	Differs bool
	// CheckError は、依存の情報を読めなかったか、Expected を解決できなかったときの理由。
	CheckError string
}

// PreparedSource は、ソースの参照先を解決し、ビルドに使えるようにしたもの。UI で、使っている参照先と、
// その参照先を選んだ根拠を示すのに使う。
type PreparedSource struct {
	Name  SourceName
	Rule  SourceRule
	Build BuildSource
	// Dependency は、定義に依存の規則があるときの根拠と比較。規則がなければ nil。
	Dependency *DependencyEvidence
}

// ValidateSources は、ソースの定義の集まりと、それを指すコンポーネントの定義が組み込める形かを確かめる。
// ソースの名前が1つのディレクトリの名前にできて重ならないこと、Default と Follow の両方を持たないこと、
// Follow の From、Reader、Name、Location があり、From が定義済みで、依存に循環がないこと、
// コンポーネントの Source が定義済みで、Builder があることを確かめる。
func ValidateSources(sources []SourceDefinition, defs []ComponentDefinition) error {
	_, err := SourceOrder(sources)
	if err != nil {
		return err
	}
	known := make(map[SourceName]bool, len(sources))
	for _, s := range sources {
		known[s.Name] = true
	}
	for _, d := range defs {
		if !known[d.Source] {
			return fmt.Errorf("component %q uses undefined source %q", d.Name, d.Source)
		}
		if d.Builder == "" {
			return fmt.Errorf("component %q has no builder", d.Name)
		}
	}
	return nil
}

// SourceOrder は、ソースを解決する順に並べた名前を返す。依存元（Follow.From）を、依存する側より前に置く。
// それ以外は定義の順を保つ。定義が組み込める形でなければ error を返す（ValidateSources のうちソースだけの検査）。
func SourceOrder(sources []SourceDefinition) ([]SourceName, error) {
	byName := make(map[SourceName]SourceDefinition, len(sources))
	for _, s := range sources {
		if err := validSourceName(s.Name); err != nil {
			return nil, err
		}
		if _, dup := byName[s.Name]; dup {
			return nil, fmt.Errorf("source %q is defined twice", s.Name)
		}
		byName[s.Name] = s
	}
	for _, s := range sources {
		f := s.Follow
		if f == nil {
			continue
		}
		if s.Default.Location != "" {
			return nil, fmt.Errorf("source %q has both a default reference and a dependency rule", s.Name)
		}
		if f.From == "" || f.Reader == "" || f.Name == "" || f.Location == "" {
			return nil, fmt.Errorf("source %q: dependency rule needs From, Reader, Name and Location, got %+v", s.Name, *f)
		}
		if _, ok := byName[f.From]; !ok {
			return nil, fmt.Errorf("source %q follows undefined source %q", s.Name, f.From)
		}
	}
	const (
		unvisited = iota
		visiting
		done
	)
	state := make(map[SourceName]int, len(sources))
	out := make([]SourceName, 0, len(sources))
	var visit func(SourceName) error
	visit = func(n SourceName) error {
		switch state[n] {
		case visiting:
			return fmt.Errorf("dependency cycle through source %q", n)
		case done:
			return nil
		}
		state[n] = visiting
		if f := byName[n].Follow; f != nil {
			if err := visit(f.From); err != nil {
				return err
			}
		}
		state[n] = done
		out = append(out, n)
		return nil
	}
	for _, s := range sources {
		if err := visit(s.Name); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// validSourceName は、名前が空でなく、1つのディレクトリの名前にできる（区切り、. や ..、NUL を含まない）かを確かめる。
// 取り出すディレクトリ <WorkDir>/source/<名前>/<コミット> が WorkDir の外を指さないようにするため。
func validSourceName(n SourceName) error {
	s := string(n)
	if s == "" || s == "." || s == ".." || strings.ContainsAny(s, `/\`) || strings.ContainsRune(s, 0) {
		return fmt.Errorf("invalid source name %q", s)
	}
	return nil
}
