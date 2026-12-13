package loopback_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/loopback"
)

func TestIs(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost":   true,
		"127.0.0.1":   true,
		"127.1.2.3":   true,
		"::1":         true,
		"":            false,
		"example.com": false,
		"10.0.0.1":    false,
		"::":          false,
		"[::1]":       false, // url.URL.Hostname は角かっこを外すので、ここには来ない
		"localhost.":  false, // 名前の解決はしない
	} {
		if got := loopback.Is(host); got != want {
			t.Errorf("Is(%q) = %v, want %v", host, got, want)
		}
	}
}
