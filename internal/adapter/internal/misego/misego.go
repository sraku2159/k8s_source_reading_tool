// Package misego は、mise で入れた Go でコマンドを動かす方法を1か所にまとめる。Kubernetes と etcd のビルドの方法
// （internal/adapter/builder）と、Delve を入れる所（internal/adapter/delve）が使う。
package misego

import "github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"

// relocatableGo は、go コマンドが、自分の置いてある場所から GOROOT を求めるようになった Go のバージョン
// （https://go.dev/doc/go1.9#goroot）。
const relocatableGo = "1.9"

// gorootScript は、mise がこれから入れる場所を GOROOT に入れてから、残りの引数のコマンドを動かす。$1 は Go のバージョン。
// 場所は mise と同じ順に環境変数から決める（https://mise.jdx.dev/directories.html）。計画を作るコンテナと動かす
// コンテナは違うことがあるので、計画を作るときではなく、動かすときに求める。
const gorootScript = `installs=${MISE_INSTALLS_DIR:-${MISE_DATA_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/mise}/installs}
export GOROOT="$installs/go/$1"
shift
exec "$@"`

// scriptName は、sh -c に渡す $0（エラーの表示に出る名前）。
const scriptName = "kaidoku-mise-go"

// Exec は、Go goVersion（例: 1.26.2）で command を動かすコマンドを返す。その Go がなければ、mise が入れてから動かす。
//
// Go 1.8 以前では、GOROOT も渡す。mise は Go を入れた最後に、GOROOT を渡さずに go version で確かめる。Go 1.8 以前の公式の
// 配布物は、GOROOT がないと、置いた場所によらず /usr/local/go を使うので、そこに Go がなければ入れるのに失敗する（#963）。
// Go 1.9 以降には渡さない。要らないうえに、1.24 のように省略したバージョンでは、mise が入れる場所の名前が 1.24.13 のように違う。
func Exec(goVersion string, command ...string) []string {
	run := append([]string{"mise", "exec", "go@" + goVersion, "--"}, command...)
	if domain.CompareGoVersions(goVersion, relocatableGo) >= 0 {
		return run
	}
	return append([]string{"sh", "-c", gorootScript, scriptName, goVersion}, run...)
}
