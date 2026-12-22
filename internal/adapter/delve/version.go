package delve

import (
	"debug/buildinfo"
	"fmt"
	"strconv"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gobinary"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// delveVersion は、使う Delve のバージョンと、その待ち受け方。
type delveVersion struct {
	Version string
	Listen  listenKind
}

// VersionFor は、goVersion（例: go1.26.2）でビルドしたバイナリを追える Delve のバージョンを返す。
func (d Definition) VersionFor(goVersion string) (string, error) {
	v, err := d.delveFor(goVersion)
	return v.Version, err
}

// delveFor は、goVersion でビルドしたバイナリを追える Delve を選ぶ。Delve はマイナーバージョンの範囲で追える Go を決めるので、
// マイナーバージョンだけを見る（リリース候補や、独自に付けた後ろの文字によらない）。
func (d Definition) delveFor(goVersion string) (delveVersion, error) {
	minor, err := goMinor(goVersion)
	if err != nil {
		return delveVersion{}, err
	}
	var facts domain.Facts
	facts.Set(domain.FactGoVersion, fmt.Sprintf("1.%d", minor))
	sel := domain.SelectCandidate(d.versions, facts)
	if sel.Chosen == nil {
		return delveVersion{}, fmt.Errorf("no Delve version supports %s: %w", goVersion, domain.ErrInvalidArgument)
	}
	return delveVersion{Version: sel.Chosen.ID, Listen: sel.Chosen.Value}, nil
}

// goMinor は go1.N または go1.N.M の N を返す。go1.27rc1 のような版も受け付ける。
func goMinor(goVersion string) (int, error) {
	rest, ok := strings.CutPrefix(goVersion, "go1.")
	if !ok {
		return 0, fmt.Errorf("go version %q: %w", goVersion, domain.ErrInvalidArgument)
	}
	end := strings.IndexFunc(rest, func(r rune) bool { return r < '0' || r > '9' })
	if end == 0 {
		return 0, fmt.Errorf("go version %q: %w", goVersion, domain.ErrInvalidArgument)
	}
	if end > 0 {
		rest = rest[:end]
	}
	return strconv.Atoi(rest)
}

// readBuildInfo は、動いているプロセスのバイナリのビルドの情報を読む。/proc/<pid>/exe は、ビルドし直しで
// ファイルが置き換わっても、動いているバイナリそのものを指す。読めないとき（Linux 以外）は binaryPath を読む。
func readBuildInfo(pid int, binaryPath string) (*buildinfo.BuildInfo, error) {
	bi, err := gobinary.ReadInfo(fmt.Sprintf("/proc/%d/exe", pid))
	if err == nil || binaryPath == "" {
		return bi, err
	}
	return gobinary.ReadInfo(binaryPath)
}
