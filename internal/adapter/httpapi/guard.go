package httpapi

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// loopbackHosts は、UI と API を開いてよいホスト名。ブラウザは別のサイトの JavaScript からの
// リクエストにも Origin を付け、DNS を書き換えた攻撃（DNS rebinding）のリクエストは Host が別の名前になる。
// どちらも、待ち受けた localhost のアドレスの名前だけを通して防ぐ。
var loopbackHosts = map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true}

// guard は、Host と Origin のヘッダーを検査する。port は待ち受けているポート。
//
//   - Host は、localhost のどれかの名前で、ポートが port でなければならない。
//   - Origin は、あれば http://<上と同じ Host> でなければならない。ない（同じオリジンの GET や curl など）ときは通す。
func guard(port string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowedHost(r.Host, port) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && !allowedOrigin(origin, port) {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func allowedHost(hostport, port string) bool {
	host, p, err := net.SplitHostPort(hostport)
	if err != nil {
		return false
	}
	return loopbackHosts[strings.ToLower(host)] && p == port
}

func allowedOrigin(origin, port string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.Path != "" || u.User != nil {
		return false
	}
	return allowedHost(u.Host, port)
}
