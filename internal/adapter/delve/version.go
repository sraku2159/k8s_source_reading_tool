package delve

import (
	"debug/buildinfo"
	"debug/elf"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// delveVersion は、1つの Delve のバージョンと、それが追える Go のマイナーバージョンの範囲（両端を含む）、待ち受け方。
type delveVersion struct {
	Version      string
	MinGo, MaxGo int
	Listen       listenKind
}

// delveVersions は、使う Delve の版を新しい順に並べたもの。範囲は各版の pkg/goversion/compat.go の
// MinSupportedVersionOfGoMinor と MaxSupportedVersionOfGoMinor から写した（docs/decisions/0005 の「決めたこと」の2）。
//
//   - v1.27.2: https://github.com/go-delve/delve/blob/v1.27.2/pkg/goversion/compat.go（Go 1.25〜1.27）
//   - v1.26.3: https://github.com/go-delve/delve/blob/v1.26.3/pkg/goversion/compat.go（Go 1.24〜1.26）
//   - v1.25.0: https://github.com/go-delve/delve/blob/v1.25.0/pkg/goversion/compat.go（Go 1.21〜1.24）
//   - v1.22.1: https://github.com/go-delve/delve/blob/v1.22.1/pkg/goversion/compat.go（Go 1.19〜1.22）
//   - v1.21.0: https://github.com/go-delve/delve/blob/v1.21.0/pkg/goversion/compat.go（Go 1.18〜1.21）
//   - v1.7.3: https://github.com/go-delve/delve/blob/v1.7.3/pkg/goversion/compat.go（Go 1.15〜1.17）
//   - v1.5.0: https://github.com/go-delve/delve/blob/v1.5.0/pkg/goversion/compat.go（Go 1.12〜1.15）
//
// 範囲が重なる Go のバージョンには、新しいほうの Delve を使う。バージョンを足すときは、契約テスト
// （contract_delve_test.go）にもそのバージョンを足す。Unix ドメインソケットで待ち受けられるのは v1.22.1 から
// （https://github.com/go-delve/delve/blob/v1.22.1/CHANGELOG.md の #3655）なので、それより前は listenTCPLocalhost にする。
var delveVersions = []delveVersion{
	{Version: "v1.27.2", MinGo: 25, MaxGo: 27, Listen: listenUnix},
	{Version: "v1.26.3", MinGo: 24, MaxGo: 26, Listen: listenUnix},
	{Version: "v1.25.0", MinGo: 21, MaxGo: 24, Listen: listenUnix},
	{Version: "v1.22.1", MinGo: 19, MaxGo: 22, Listen: listenUnix},
	{Version: "v1.21.0", MinGo: 18, MaxGo: 21, Listen: listenTCPLocalhost},
	{Version: "v1.7.3", MinGo: 15, MaxGo: 17, Listen: listenTCPLocalhost},
	{Version: "v1.5.0", MinGo: 12, MaxGo: 15, Listen: listenTCPLocalhost},
}

// DelveVersionFor は、goVersion（例: go1.26.2）でビルドしたバイナリを追える Delve の版を返す。
func DelveVersionFor(goVersion string) (string, error) {
	v, err := delveFor(goVersion)
	return v.Version, err
}

// delveFor は、goVersion でビルドしたバイナリを追える Delve を delveVersions から選ぶ。
func delveFor(goVersion string) (delveVersion, error) {
	minor, err := goMinor(goVersion)
	if err != nil {
		return delveVersion{}, err
	}
	for _, v := range delveVersions {
		if v.MinGo <= minor && minor <= v.MaxGo {
			return v, nil
		}
	}
	return delveVersion{}, fmt.Errorf("no Delve version supports %s: %w", goVersion, domain.ErrInvalidArgument)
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
	bi, err := readBinaryInfo(fmt.Sprintf("/proc/%d/exe", pid))
	if err == nil || binaryPath == "" {
		return bi, err
	}
	return readBinaryInfo(binaryPath)
}

// readBinaryInfo は、バイナリ path のビルドの情報を読む。ビルドの情報（.go.buildinfo）を持たない Go 1.12 以前の
// ELF では、runtime.buildVersion の値だけを GoVersion に入れて返す。
func readBinaryInfo(path string) (*buildinfo.BuildInfo, error) {
	bi, err := buildinfo.ReadFile(path)
	if err == nil {
		return bi, nil
	}
	v, verr := runtimeBuildVersion(path)
	if verr != nil {
		return nil, err
	}
	return &buildinfo.BuildInfo{GoVersion: v}, nil
}

// maxVersionLen は、runtime.buildVersion として読む長さの上限（壊れたバイナリで大きな領域を読まないため）。
const maxVersionLen = 128

// runtimeBuildVersion は、64 ビットのリトルエンディアンの ELF path の変数 runtime.buildVersion（string）の値を読む。
func runtimeBuildVersion(path string) (string, error) {
	f, err := elf.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	syms, err := f.Symbols()
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(syms, func(s elf.Symbol) bool { return s.Name == "runtime.buildVersion" })
	if i < 0 {
		return "", errors.New("no runtime.buildVersion")
	}
	header, err := readAddr(f, syms[i].Value, 16) // string の先頭の番地と長さ
	if err != nil {
		return "", err
	}
	n := binary.LittleEndian.Uint64(header[8:])
	if n == 0 || n > maxVersionLen {
		return "", fmt.Errorf("runtime.buildVersion has length %d", n)
	}
	text, err := readAddr(f, binary.LittleEndian.Uint64(header), int(n))
	return string(text), err
}

// readAddr は、f を読み込んだときの番地 addr から n バイトを、ファイルの中身から読む。
func readAddr(f *elf.File, addr uint64, n int) ([]byte, error) {
	for _, p := range f.Progs {
		if p.Type == elf.PT_LOAD && p.Vaddr <= addr && addr-p.Vaddr < p.Filesz {
			b := make([]byte, n)
			_, err := p.ReadAt(b, int64(addr-p.Vaddr))
			return b, err
		}
	}
	return nil, fmt.Errorf("address %#x is not in the file", addr)
}
