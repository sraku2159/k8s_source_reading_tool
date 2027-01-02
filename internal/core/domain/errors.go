package domain

import (
	"errors"
	"fmt"
)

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
	// ErrInvalidArgument は、空の名前やバージョンなど、パス以外の受け付けない入力を表す。
	ErrInvalidArgument = errors.New("invalid argument")
	// ErrNotReady は、前提の操作（環境の作成、ビルド、アタッチしなど）が済んでいないことを表す。
	ErrNotReady = errors.New("not ready")
	// ErrComponentNotRunning は、コンポーネントのプロセスが動いていないことを表す。ErrNotReady の1つで、errors.Is で
	// ErrNotReady とも一致する。
	ErrComponentNotRunning = fmt.Errorf("component is not running: %w", ErrNotReady)
	// ErrDebuggerAttached は、プロセスにデバッガが付いているあいだは、できない操作であることを表す（付いているデバッガがコアダンプを
	// 取れないときのスナップショット）。ErrNotReady の1つで、errors.Is で ErrNotReady とも一致する。
	ErrDebuggerAttached = fmt.Errorf("a debugger is attached: %w", ErrNotReady)
	// ErrFunctionNotInBinary、ErrFileNotInBinary、ErrLineNotInBinary は、ブレークポイントを置く場所が、動いているバイナリに
	// ないこと（関数がない、ファイルが入っていない、その行に当たるコードがない）を表す。port.DebugSession の SetBreakpoint が、
	// 理由が分かるときに包んで返す。ErrNotFound の1つで、errors.Is で ErrNotFound とも一致する。
	ErrFunctionNotInBinary = fmt.Errorf("the function is not in the binary: %w", ErrNotFound)
	ErrFileNotInBinary     = fmt.Errorf("the file is not in the binary: %w", ErrNotFound)
	ErrLineNotInBinary     = fmt.Errorf("the line has no code in the binary: %w", ErrNotFound)
	// ErrSourceUnreachable は、参照先のリポジトリ（GitHub など）につながらないか、断られたため、手元にないソースを取り出せないことを表す。
	// リポジトリや参照先がないと分かったときは ErrNotFound にする。
	ErrSourceUnreachable = errors.New("the source repository is unreachable")
	// ErrHistoryIncomplete は、リポジトリの残りの履歴をまだダウンロードしていないため、変更の履歴を読めないことを表す（HistoryDownload）。
	// ErrNotReady の1つで、errors.Is で ErrNotReady とも一致する。
	ErrHistoryIncomplete = fmt.Errorf("the rest of the history has not been downloaded yet: %w", ErrNotReady)
	// ErrUnfinishedStop は、強制終了したプロセスがまだ残っていて、コンポーネントを止め終えられないことを表す（ほかのデバッガが
	// アタッチしているときなど）。
	ErrUnfinishedStop = errors.New("the process has not gone away yet")
	// ErrConflict は、読んだあとでほかの書き換えが先に入ったため、書き換えなかったことを表す（楽観ロック）。
	ErrConflict = errors.New("conflict")
)

// 追跡をアタッチできなかった理由を表すエラー（docs/decisions/0020-submit-when-recording-fails.md）。port.Tracer の実装は、
// 理由が分かるときにこれらを包んで返す。
var (
	// ErrTracefsMissing は、追跡に使う tracefs がない（マウントされていない）ことを表す。
	ErrTracefsMissing = errors.New("tracefs is missing")
	// ErrTracingPermission は、eBPF の読み込みや uprobe のアタッチを権限で断られたことを表す。
	ErrTracingPermission = errors.New("tracing is not permitted")
	// ErrAgentUnreachable は、コンポーネントの Box のエージェントにつながらないことを表す。
	ErrAgentUnreachable = errors.New("agent is unreachable")
	// ErrProcessExited は、アタッチする相手のプロセスがもう終わっていて、同じコンポーネントのほかのプロセスも動いていないことを表す。
	// ErrNotFound の1つで、errors.Is で ErrNotFound とも一致する。確かめられないとき（別のプロセスに起動し直したなど）は ErrNotFound にする。
	ErrProcessExited = fmt.Errorf("the process has exited: %w", ErrNotFound)
)

// ComponentError は、どのコンポーネントで起きたかを添えたエラー。Unwrap で元のエラーに戻るので、errors.Is で元の
// エラーの種類も判定できる。
type ComponentError struct {
	Component ComponentName
	Err       error
}

func (e ComponentError) Error() string {
	if e.Err == nil {
		return string(e.Component)
	}
	return string(e.Component) + ": " + e.Err.Error()
}

func (e ComponentError) Unwrap() error { return e.Err }
