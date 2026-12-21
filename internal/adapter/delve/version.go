package delve

import (
	"debug/buildinfo"
	"fmt"
	"strconv"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// delveVersion は、1つの Delve の版と、その版が追える Go の版の範囲（マイナー版、両端を含む）。
type delveVersion struct {
	Version      string
	MinGo, MaxGo int
}

// delveVersions は、使う Delve の版を新しい順に並べたもの。範囲は各版の pkg/goversion/compat.go の
// MinSupportedVersionOfGoMinor と MaxSupportedVersionOfGoMinor から写した（docs/decisions/0005 の「決めたこと」の2）。
//
//   - v1.27.2: https://github.com/go-delve/delve/blob/v1.27.2/pkg/goversion/compat.go（Go 1.25〜1.27）
//   - v1.26.3: https://github.com/go-delve/delve/blob/v1.26.3/pkg/goversion/compat.go（Go 1.24〜1.26）
//   - v1.25.0: https://github.com/go-delve/delve/blob/v1.25.0/pkg/goversion/compat.go（Go 1.21〜1.24）
//   - v1.22.1: https://github.com/go-delve/delve/blob/v1.22.1/pkg/goversion/compat.go（Go 1.19〜1.22）
//
// 範囲が重なる Go のバージョンには、新しいほうの Delve を使う。バージョンを足すときは、契約テスト
// （contract_delve_test.go）にもそのバージョンを足す。v1.22.0 以前の dlv は Unix ドメインソケットで待ち受けられない
// （v1.22.1 の CHANGELOG の #3655）ので、この表に足すだけでは動かない。
var delveVersions = []delveVersion{
	{Version: "v1.27.2", MinGo: 25, MaxGo: 27},
	{Version: "v1.26.3", MinGo: 24, MaxGo: 26},
	{Version: "v1.25.0", MinGo: 21, MaxGo: 24},
	{Version: "v1.22.1", MinGo: 19, MaxGo: 22},
}

// DelveVersionFor は、goVersion（例: go1.26.2）でビルドしたバイナリを追える Delve の版を返す。
func DelveVersionFor(goVersion string) (string, error) {
	minor, err := goMinor(goVersion)
	if err != nil {
		return "", err
	}
	for _, v := range delveVersions {
		if v.MinGo <= minor && minor <= v.MaxGo {
			return v.Version, nil
		}
	}
	return "", fmt.Errorf("no Delve version supports %s: %w", goVersion, domain.ErrInvalidArgument)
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
	bi, err := buildinfo.ReadFile(fmt.Sprintf("/proc/%d/exe", pid))
	if err == nil || binaryPath == "" {
		return bi, err
	}
	return buildinfo.ReadFile(binaryPath)
}
