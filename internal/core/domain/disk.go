package domain

import (
	"fmt"
	"strings"
	"time"
)

// DiskKind は、ディスクを使っているものの種類（docs/decisions/0036-dynamic-capabilities.md の「ディスク管理」）。
type DiskKind string

const (
	// DiskSource は、取り出したソース。DiskEntry の Source と Commit で、どのバージョンかを表す。ビルドの出力は含まない。
	DiskSource DiskKind = "source"
	// DiskBuildCache は、取り出したソースの中に置くビルドの出力とキャッシュ（ビルドし直せば作り直せる）。Source と
	// Commit は DiskSource と同じ。
	DiskBuildCache DiskKind = "build-cache"
	// DiskBinary は、ビルドしたバイナリの複製。Name はコンポーネントの名前。
	DiskBinary DiskKind = "binary"
	// DiskGo は、ビルドに使う Go。Name は Go のバージョン。
	DiskGo DiskKind = "go"
	// DiskDelve は、Delve。Name は Delve のバージョン。
	DiskDelve DiskKind = "delve"
	// DiskModules は、ビルドで使った外部のモジュールのソース（モジュールキャッシュ）。
	DiskModules DiskKind = "modules"
	// DiskToolCache は、ツールを入れるときのキャッシュ。
	DiskToolCache DiskKind = "tool-cache"
	// DiskRepository は、ソースの git の履歴。取得元ごとに1つで、バージョンでは分かれない。
	DiskRepository DiskKind = "repository"
	// DiskNavigator は、定義や呼び出し元を探すためのキャッシュ（gopls）。
	DiskNavigator DiskKind = "navigator"
	// DiskEdits は、ソースを書き換えたバージョン。
	DiskEdits DiskKind = "edits"
	// DiskTraces は、トレース。
	DiskTraces DiskKind = "traces"
	// DiskSnapshots は、スナップショット（コンポーネントを止めて取ったものと、関数の入口で取ったもの）。
	DiskSnapshots DiskKind = "snapshots"
)

// DiskEntry は、ディスクを使っているもの1つ。
type DiskEntry struct {
	Kind DiskKind
	// Source と Commit は、DiskSource と DiskBuildCache のバージョン。ほかの種類では空。
	Source SourceName
	Commit string
	// Tags は、Commit に付いたタグ（v1.36.0 など）。なければ nil。DiskSource だけが持つ。
	Tags []string
	// Name は、同じ種類の中で見分ける名前。種類に1つしかなければ空。
	Name string
	// Bytes は、ディスクで実際に使っている大きさ。
	Bytes int64
	// UsedAt は、最後に使った時刻（ソースでは、最後に取り出した時刻）。分からなければゼロ値。
	UsedAt time.Time
}

// DiskSpace は、保存先のディスクの大きさ（バイト）。
type DiskSpace struct {
	Total int64
	// Free は、ツールが使える空き。
	Free int64
}

// CheckDiskRemoval は、kind、source、commit で、取り出したソースのバージョンの1つを指しているかを確かめる。kind が DiskSource と
// DiskBuildCache のほかのときと、source か commit が1つのディレクトリの名前にならないとき（空、区切りを含む、. で始まる）は、
// ErrInvalidArgument を返す。
func CheckDiskRemoval(kind DiskKind, source SourceName, commit string) error {
	if kind != DiskSource && kind != DiskBuildCache {
		return fmt.Errorf("%q cannot be removed: %w", kind, ErrInvalidArgument)
	}
	for _, part := range []string{string(source), commit} {
		if part == "" || strings.HasPrefix(part, ".") || strings.ContainsAny(part, "/\\\x00") {
			return fmt.Errorf("source %q at commit %q is not a version: %w", source, commit, ErrInvalidArgument)
		}
	}
	return nil
}
