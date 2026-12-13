// Package loopback は、ホストの名前がループバック（自分の機械）を指すかを判定する。
// 平文の http を許してよい相手か、外に出ない URL かを確かめるのに、いくつかのアダプタが使う。
package loopback

import "net"

// Is は、host が "localhost" か、ループバックの IP アドレス（127.0.0.0/8、::1）なら true を返す。
// host はポートを含まない名前（url.URL.Hostname の値）。名前の解決はしない。
func Is(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
