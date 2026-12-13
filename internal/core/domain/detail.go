package domain

import "fmt"

// 詳しく記録する関数を、1回の記録でスナップショットを取る回数（docs/decisions/0019-detailed-functions.md の「決めたこと」の2。
// 関数ごとに最初の N 回）。上限は、ディスクの合計の上限とは別に、1つの関数でスナップショットが溜まりすぎないためのもの。
const (
	DefaultCaptureLimit = 3
	MaxCaptureLimit     = 20
)

// DetailedFunction は、詳しく記録する関数（docs/requirements.md の「詳しく記録する関数」）。指定した関数の入口で
// プロセスのスナップショットを取り、すべてのフレームの引数とローカル変数を、あとから開いたところだけ順に、どこまでも
// 展開できる（docs/decisions/0019-detailed-functions.md の案G。どこまで開くかの指定はない、#451）。
type DetailedFunction struct {
	Component ComponentName
	// Function は関数のシンボル。Probe.Function と同じ決まりで書く
	// （例: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment）。
	Function string
	// Limit は、1回の記録でこの関数のスナップショットを取る回数（1 から MaxCaptureLimit）。0 は DefaultCaptureLimit。
	Limit int
}

// CaptureLimit は、1回の記録でこの関数のスナップショットを取る回数を返す（Limit が 0 なら DefaultCaptureLimit）。
func (f DetailedFunction) CaptureLimit() int {
	if f.Limit == 0 {
		return DefaultCaptureLimit
	}
	return f.Limit
}

// Key は、詳しく記録する関数をコンポーネントと関数で見分ける鍵を返す。回数は含めない。
func (f DetailedFunction) Key() DetailedFunctionKey {
	return DetailedFunctionKey{Component: f.Component, Function: f.Function}
}

// Validate は、コンポーネントと関数が空でなく、回数が範囲の中かを確かめる。満たさなければ ErrInvalidArgument を包んで返す。
func (f DetailedFunction) Validate() error {
	if err := f.Key().Validate(); err != nil {
		return err
	}
	if f.Limit < 0 || f.Limit > MaxCaptureLimit {
		return fmt.Errorf("detailed function %s %s: limit %d is out of range 1..%d (0 for %d): %w",
			f.Component, f.Function, f.Limit, MaxCaptureLimit, DefaultCaptureLimit, ErrInvalidArgument)
	}
	return nil
}

// DetailedFunctionKey は、詳しく記録する関数を見分ける鍵（コンポーネントと関数）。
type DetailedFunctionKey struct {
	Component ComponentName
	Function  string
}

// Validate は、コンポーネントと関数が空でないかを確かめる。空なら ErrInvalidArgument を包んで返す。
func (k DetailedFunctionKey) Validate() error {
	if k.Component == "" || k.Function == "" {
		return fmt.Errorf("detailed function %q %q needs both a component and a function: %w", k.Component, k.Function, ErrInvalidArgument)
	}
	return nil
}
