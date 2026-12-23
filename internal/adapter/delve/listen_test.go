package delve

import (
	"slices"
	"testing"
)

func TestListenArgs(t *testing.T) {
	for kind, want := range map[listenKind][]string{
		listenUnix:         {"--listen=unix:/d/dlv.sock"},
		listenTCPLocalhost: {"--listen=127.0.0.1:0", "--only-same-user=true"},
	} {
		if got := kind.args("/d/dlv.sock"); !slices.Equal(got, want) {
			t.Errorf("%s args = %q, want %q", kind, got, want)
		}
	}
}

func TestListenAddress(t *testing.T) {
	const sock = "/d/dlv.sock"
	for _, c := range []struct {
		name          string
		kind          listenKind
		output        string
		network, addr string
	}{
		{"unix", listenUnix, "", "unix", sock},
		{"tcp", listenTCPLocalhost, "mise go@1.18.10\nAPI server listening at: 127.0.0.1:41234\nwarn\n", "tcp", "127.0.0.1:41234"},
		{"tcp, no line yet", listenTCPLocalhost, "mise go@1.18.10\n", "", ""},
		{"tcp, half a line", listenTCPLocalhost, "API server listening at: 127.0.0.1:41", "", ""},
		{"tcp, not loopback", listenTCPLocalhost, "API server listening at: 0.0.0.0:41234\n", "", ""},
		{"tcp, not an address", listenTCPLocalhost, "API server listening at: /d/dlv.sock\n", "", ""},
	} {
		network, addr, ok := c.kind.address(sock, c.output)
		if network != c.network || addr != c.addr || ok != (c.network != "") {
			t.Errorf("%s: address = %q %q %v, want %q %q", c.name, network, addr, ok, c.network, c.addr)
		}
	}
}

// どの Delve にも待ち受け方を書く。Unix ドメインソケットで待ち受けられるのは v1.22.1 からで、それより新しいものは TCP を使わない。
func TestEveryDelveVersionHasAListenKind(t *testing.T) {
	tcp := []string{"v1.21.0", "v1.7.3", "v1.5.0"}
	for _, v := range Builtin().versions {
		want := listenUnix
		if slices.Contains(tcp, v.ID) {
			want = listenTCPLocalhost
		}
		if v.Value.Listen != want {
			t.Errorf("Delve %s listens on %q, want %q", v.ID, v.Value.Listen, want)
		}
	}
}
