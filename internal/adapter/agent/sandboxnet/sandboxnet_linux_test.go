package sandboxnet_test

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/vishvananda/netlink"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/sandboxnet"
)

// testCIDR は、テストが配る IP の範囲。手元のネットワークとぶつかりにくい範囲にする。
var testCIDR = netip.MustParsePrefix("10.251.0.0/24")

// newNetwork は、veth を作れる（CAP_NET_ADMIN がある）ときだけ Network を返し、テストの終わりにサンドボックスを
// すべて消す。作れなければテストを skip する。
func newNetwork(t *testing.T) *sandboxnet.Network {
	t.Helper()
	probe := netlink.NewLinkAttrs()
	probe.Name = "kdprobe0"
	if err := netlink.LinkAdd(&netlink.Veth{LinkAttrs: probe, PeerName: "kdprobe1"}); err != nil {
		t.Skipf("cannot create network interfaces here (needs CAP_NET_ADMIN): %v", err)
	}
	if l, err := netlink.LinkByName(probe.Name); err == nil {
		netlink.LinkDel(l) //nolint:errcheck
	}
	n, err := sandboxnet.New(sandboxnet.Config{PodCIDR: testCIDR})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() {
		list, _ := n.ListSandboxes(t.Context())
		for _, sb := range list {
			if err := n.DeleteSandbox(t.Context(), sb.Spec.UID); err != nil {
				t.Errorf("cleanup: %v", err)
			}
		}
	})
	return n
}

func TestSandboxAPI(t *testing.T) {
	agenttest.RunSandboxAPI(t, func(t *testing.T) agent.SandboxAPI { return newNetwork(t) })
}

func TestNewRejectsBadCIDR(t *testing.T) {
	for _, p := range []string{"fd00::/64", "10.0.0.0/31", "10.0.0.0/32"} {
		if _, err := sandboxnet.New(sandboxnet.Config{PodCIDR: netip.MustParsePrefix(p)}); err == nil {
			t.Errorf("New(%s) succeeded, want an error", p)
		}
	}
	if _, err := sandboxnet.New(sandboxnet.Config{}); err == nil {
		t.Error("New with no CIDR succeeded, want an error")
	}
}

// Node の側（テストの namespace）から Pod の IP のポートに届き、Pod の名前が返る。消したら届かない。
func TestReachableFromNode(t *testing.T) {
	n := newNetwork(t)
	sb, err := n.CreateSandbox(t.Context(), agent.SandboxSpec{UID: "u1", Namespace: "default", Name: "web-1", Ports: []agent.SandboxPort{
		{Name: "http", Protocol: agent.ProtocolTCP, Port: 8080},
		{Name: "dns", Protocol: agent.ProtocolUDP, Port: 5353},
	}})
	if err != nil {
		t.Fatalf("CreateSandbox: %v", err)
	}
	if !testCIDR.Contains(sb.IP) {
		t.Errorf("IP %v is outside %v", sb.IP, testCIDR)
	}
	url := "http://" + net.JoinHostPort(sb.IP.String(), "8080") + "/"
	client := &http.Client{Timeout: 5 * time.Second}
	res, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if got := strings.TrimSpace(string(body)); got != "default/web-1" {
		t.Errorf("TCP answer = %q, want default/web-1", got)
	}

	c, err := net.DialTimeout("udp4", net.JoinHostPort(sb.IP.String(), "5353"), 5*time.Second)
	if err != nil {
		t.Fatalf("dial udp: %v", err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second)) //nolint:errcheck
	if _, err := c.Write([]byte("hello")); err != nil {
		t.Fatalf("write udp: %v", err)
	}
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		t.Fatalf("read udp: %v", err)
	}
	if got := strings.TrimSpace(line); got != "default/web-1" {
		t.Errorf("UDP answer = %q, want default/web-1", got)
	}

	if err := n.DeleteSandbox(t.Context(), "u1"); err != nil {
		t.Fatalf("DeleteSandbox: %v", err)
	}
	if _, err := (&http.Client{Timeout: time.Second}).Get(url); err == nil {
		t.Error("GET after DeleteSandbox succeeded, want an error")
	}
}
