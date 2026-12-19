//go:build linux

// eBPF の NetObserver の契約テスト。root か、eBPF とネットワークを触れるケーパビリティと、nft のコマンドが要る。
// テストのプロセスを新しい network namespace で動かし直し、その中に DNAT のルール（127.0.0.2:80 → 127.0.0.1 の
// 待ち受け）を置いて接続を起こす。手元の network namespace のルールは触らない。用意できない環境（CI など）では飛ばす。
//
//	sudo -E env "PATH=$PATH" go test -count=1 -v ./internal/adapter/netobserver/ebpf/
package ebpf_test

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/netobserver/ebpf"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// inNetnsEnv は、新しい network namespace で動かし直したテストのプロセスに付ける。値は用意できなかった理由
// （空なら用意できた）。
const inNetnsEnv = "KAIDOKU_NETOBSERVER_EBPF_NETNS"

const (
	serviceIP   = "127.0.0.2"
	servicePort = 80
)

// TestMain は、テストを新しい network namespace で動かし直す。作れなければ、理由を付けてこのまま動かす
// （eBPF のテストは飛ばす）。
func TestMain(m *testing.M) {
	if _, ok := os.LookupEnv(inNetnsEnv); ok {
		os.Exit(m.Run())
	}
	cmd := exec.Command(os.Args[0], os.Args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), inNetnsEnv+"=")
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET}
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		os.Exit(0)
	case errors.As(err, &exit) && exit.Exited():
		os.Exit(exit.ExitCode())
	}
	os.Setenv(inNetnsEnv, fmt.Sprintf("cannot make a network namespace: %v", err))
	os.Exit(m.Run())
}

// requireNetns は、新しい network namespace と DNAT のルールを用意できない環境ではテストを飛ばし、用意できたら
// 待ち受けのアドレスを返す。
func requireNetns(t *testing.T) *net.TCPAddr {
	t.Helper()
	if why := os.Getenv(inNetnsEnv); why != "" {
		t.Skip(why)
	}
	if err := loopbackUp(); err != nil {
		t.Skipf("cannot bring lo up: %v", err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	backend := ln.Addr().(*net.TCPAddr)
	rules := fmt.Sprintf(`table ip kaidoku_test {
	chain output {
		type nat hook output priority -100;
		ip daddr %s tcp dport %d dnat to 127.0.0.1:%d
	}
}`, serviceIP, servicePort, backend.Port)
	nft := exec.Command("nft", "-f", "-")
	nft.Stdin = strings.NewReader(rules)
	if out, err := nft.CombinedOutput(); err != nil {
		t.Skipf("cannot add a DNAT rule with nft: %v: %s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("nft", "delete", "table", "ip", "kaidoku_test").Run() })
	return backend
}

// loopbackUp は lo を上げる（新しい network namespace の lo は下がっている）。
func loopbackUp() error {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	ifr, err := unix.NewIfreq("lo")
	if err != nil {
		return err
	}
	if err := unix.IoctlIfreq(fd, unix.SIOCGIFFLAGS, ifr); err != nil {
		return err
	}
	ifr.SetUint16(ifr.Uint16() | unix.IFF_UP)
	return unix.IoctlIfreq(fd, unix.SIOCSIFFLAGS, ifr)
}

// requireEBPF は、netfilter の BPF を取り付けられない環境ではテストを飛ばす。
func requireEBPF(t *testing.T, o *ebpf.Observer, c domain.ComponentName) {
	t.Helper()
	s, err := o.Attach(t.Context(), c)
	if errors.Is(err, domain.ErrTracingPermission) {
		t.Skipf("eBPF needs root or CAP_BPF and CAP_NET_ADMIN: %v", err)
	}
	if err != nil {
		t.Skipf("cannot attach a netfilter BPF program (kernel 6.4 or later is needed): %v", err)
	}
	if err := s.Detach(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// connect は Service の宛先に TCP でつなぎ、観測されるはずの組を返す。
func connect(t *testing.T, backend *net.TCPAddr) domain.FlowFacts {
	t.Helper()
	c, err := net.Dial("tcp4", net.JoinHostPort(serviceIP, strconv.Itoa(servicePort)))
	if err != nil {
		t.Fatalf("connect to the service: %v", err)
	}
	defer c.Close()
	local := c.LocalAddr().(*net.TCPAddr)
	return domain.FlowFacts{
		Protocol: domain.FlowTCP,
		Hook:     domain.FlowLocalOut,
		Original: domain.FlowTuple{SrcIP: local.IP.String(), SrcPort: local.Port, DstIP: serviceIP, DstPort: servicePort},
		Reply:    domain.FlowTuple{SrcIP: backend.IP.String(), SrcPort: backend.Port, DstIP: local.IP.String(), DstPort: local.Port},
	}
}

func TestContract(t *testing.T) {
	const node domain.ComponentName = "kube-proxy-0"
	const buffer = 16
	contract.RunNetObserver(t, func(t *testing.T) contract.NetObserverFixture {
		backend := requireNetns(t)
		observer := ebpf.New(ebpf.Config{Components: []domain.ComponentName{node}, Buffer: buffer})
		requireEBPF(t, observer, node)
		return contract.NetObserverFixture{
			Observer:  observer,
			Component: node,
			Missing:   "kube-proxy-9",
			Trigger:   func(t *testing.T) domain.FlowFacts { return connect(t, backend) },
			Overflow: func(t *testing.T) int {
				const n = buffer * 4
				for range n {
					connect(t, backend)
				}
				return n
			},
		}
	})
}

// TestUnknownComponentLoadsNothing は、知らないコンポーネントには、カーネルに何も読み込まずに ErrNotFound を返す
// ことを確かめる（権限のない環境でも動く）。
func TestUnknownComponentLoadsNothing(t *testing.T) {
	o := ebpf.New(ebpf.Config{Components: []domain.ComponentName{"kube-proxy-0"}})
	if _, err := o.Attach(t.Context(), "etcd-0"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Attach(etcd-0) = %v, want ErrNotFound", err)
	}
}
