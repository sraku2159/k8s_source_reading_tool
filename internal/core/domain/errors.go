package domain

import "errors"

// 拡張点の実装が返す共通のエラー。実装は errors.Is で判定できる形（%w で包むなど）で返す。
var (
	// ErrNotFound は、指定した名前や ID のものが存在しないことを表す。
	ErrNotFound = errors.New("not found")
	// ErrAlreadyExists は、作ろうとしたものがすでに存在することを表す。
	ErrAlreadyExists = errors.New("already exists")
	// ErrTraceFinished は、完了したトレースに書き込もうとしたことを表す。
	ErrTraceFinished = errors.New("trace already finished")
	// ErrInvalidPath は、リポジトリの外を指すパスなど、受け付けないパスを表す。
	ErrInvalidPath = errors.New("invalid path")
	// ErrInvalidArgument は、空の名前や版など、パス以外の受け付けない入力を表す。
	ErrInvalidArgument = errors.New("invalid argument")
	// ErrNotReady は、前提の操作（環境の作成、ビルド、取り付けなど）が済んでいないことを表す。
	ErrNotReady = errors.New("not ready")
)
