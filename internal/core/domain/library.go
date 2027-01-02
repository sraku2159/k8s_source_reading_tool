package domain

// LibraryFile は、コンポーネントのリポジトリの外にあるソースのファイル。Go の標準ライブラリか、モジュールキャッシュにある
// 外部のモジュールのファイルで、読むだけにする（port.LibrarySource）。
type LibraryFile struct {
	// File は、ソースを読むマシンの中の絶対パス。Position.File にそのまま使う。
	File string
	// Module はモジュールのパス（例: google.golang.org/grpc）。標準ライブラリなら空。
	Module string
	// Version は、標準ライブラリなら Go のバージョン（例: 1.26.10）、モジュールならモジュールのバージョン（例: v1.83.2）。
	Version string
	// Path は、標準ライブラリなら GOROOT の src から、モジュールならモジュールの直下からの相対パス（/ 区切り）。
	Path string
}
