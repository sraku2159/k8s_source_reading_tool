package domain

import (
	"slices"
	"time"
)

// DataWriter は、コンポーネントが保存したデータ（etcd のデータなど）に書いたソースのバージョン。etcd のデータには、
// etcd 自身と、etcd を通して書く kube-apiserver（Kubernetes）の両方が書く。
type DataWriter struct {
	Source SourceName
	// Ref は、参照先の指定（タグやブランチ）。画面に出すためのもので、作業ツリーでは空。
	Ref string
	// Commit は、解決したコミット。作業ツリーでは、その HEAD のコミット。
	Commit string
	// Time は、このバージョンで最後に起動を始めた時刻。
	Time time.Time
}

// NewDataWriter は、ソース source を r で解決したバージョンが、at に書き始めることを表す DataWriter を返す。
func NewDataWriter(source SourceName, r ResolvedSource, at time.Time) DataWriter {
	return DataWriter{Source: source, Ref: r.Spec.Ref, Commit: r.Commit, Time: at}
}

// DataHistory は、コンポーネントが保存したデータと、それに書いたバージョン
// （docs/decisions/0036-dynamic-capabilities.md の「データの互換」）。ゼロ値は、データがないことを表す。
type DataHistory struct {
	// Present は、データがあること。
	Present bool
	// Incomplete は、バージョンを残さずに書かれたデータがあり、Writers がすべてではないこと。Present で Writers が
	// 空なら、書いたバージョンは分からない。
	Incomplete bool
	// Writers は、データに書いたバージョンを、最後に起動した時刻の古い順に並べたもの。起動の前に残すので、起動に失敗して
	// 何も書かなかったバージョンも入りうる。最後の1つだけにしないのは、古いバージョンの起動に失敗しても、データを書いた
	// 新しいバージョンが分かるようにするため。
	Writers []DataWriter
}

// WithWriter は、w がデータに書き始めたあとの h を返す。データがなければ、w だけにする。同じソースの同じコミットが
// あれば、w に置き換えて最後に移す。h の Writers は書き換えない。
func (h DataHistory) WithWriter(w DataWriter) DataHistory {
	if !h.Present {
		return DataHistory{Writers: []DataWriter{w}}
	}
	h.Writers = append(slices.DeleteFunc(slices.Clone(h.Writers), func(o DataWriter) bool {
		return o.Source == w.Source && o.Commit == w.Commit
	}), w)
	return h
}
