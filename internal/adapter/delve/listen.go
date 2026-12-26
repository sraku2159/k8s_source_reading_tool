package delve

import (
	"net/netip"
	"strings"
)

// listenKind は、dlv のヘッドレスサーバーの待ち受け方。Delve のバージョンごとに定義（delve.yaml）に書く。
type listenKind string

const (
	// listenUnix は、権限 700 のディレクトリの下の Unix ドメインソケット（docs/decisions/0005 の「決めたこと」の6）。
	listenUnix listenKind = "unix"
	// listenTCPLocalhost は、127.0.0.1 の空いているポート。Unix ドメインソケットで待ち受けられない dlv だけに使う
	// （同じ「決めたこと」の7）。ほかのユーザーの接続は、dlv が --only-same-user で切る。
	listenTCPLocalhost listenKind = "tcp-localhost"
)

// listeningPrefix は、dlv が待ち受けを始めたときに出す行の、アドレスより前の部分
// （https://github.com/go-delve/delve/blob/v1.21.0/pkg/logflags/logflags.go の WriteAPIListeningMessage）。
const listeningPrefix = "API server listening at: "

// args は、dlv に渡す待ち受けの引数。sock は listenUnix で使うソケットのパス。
func (k listenKind) args(sock string) []string {
	if k == listenTCPLocalhost {
		return []string{"--listen=127.0.0.1:0", "--only-same-user=true"}
	}
	return []string{"--listen=unix:" + sock}
}

// address は、つなぐ先のネットワークとアドレスを返す。output は dlv の出力で、listenTCPLocalhost のときは、そこに出たアドレスを
// 使う。まだ出ていないか、ループバックのアドレスでなければ false を返す。
func (k listenKind) address(sock, output string) (network, addr string, ok bool) {
	if k != listenTCPLocalhost {
		return "unix", sock, true
	}
	_, rest, found := strings.Cut(output, listeningPrefix)
	line, _, complete := strings.Cut(rest, "\n")
	if !found || !complete {
		return "", "", false
	}
	ap, err := netip.ParseAddrPort(strings.TrimSpace(line))
	if err != nil || !ap.Addr().IsLoopback() {
		return "", "", false
	}
	return "tcp", ap.String(), true
}
