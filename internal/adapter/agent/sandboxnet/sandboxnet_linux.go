package sandboxnet

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"sync"
	"time"

	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netns"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Gateway は、Pod のデフォルトの経路の行き先。Node の側のすべての veth に置く。
var Gateway = netip.MustParseAddr("169.254.1.1")

// podInterface は、サンドボックスの中の veth の名前。
const podInterface = "eth0"

// Config は New の設定。
type Config struct {
	// PodCIDR は、Pod に IP を配る範囲（Node の spec.podCIDR）。IPv4 で、/30 より広いこと。
	PodCIDR netip.Prefix
}

// Network は agent.SandboxAPI の実装。
type Network struct {
	cidr  netip.Prefix
	mu    sync.Mutex
	byUID map[string]*sandbox
	used  map[netip.Addr]bool
}

var _ agent.SandboxAPI = (*Network)(nil)

type sandbox struct {
	sb      agent.Sandbox
	ns      netns.NsHandle
	hostIf  string
	closers []io.Closer
}

// New は cfg の Network を返す。PodCIDR が IPv4 でないか狭すぎれば domain.ErrInvalidArgument を返す。
func New(cfg Config) (*Network, error) {
	p := cfg.PodCIDR.Masked()
	if !p.IsValid() || !p.Addr().Is4() || p.Bits() > 30 {
		return nil, fmt.Errorf("sandboxnet: pod CIDR %v must be IPv4 and /30 or wider: %w", cfg.PodCIDR, domain.ErrInvalidArgument)
	}
	return &Network{cidr: p, byUID: map[string]*sandbox{}, used: map[netip.Addr]bool{}}, nil
}

// CreateSandbox は agent.SandboxAPI を満たす。
func (n *Network) CreateSandbox(_ context.Context, spec agent.SandboxSpec) (agent.Sandbox, error) {
	if err := spec.Validate(); err != nil {
		return agent.Sandbox{}, err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if s, ok := n.byUID[spec.UID]; ok {
		return s.sb, nil
	}
	ip, ok := n.freeIP()
	if !ok {
		return agent.Sandbox{}, fmt.Errorf("sandboxnet: no free IP in %v: %w", n.cidr, domain.ErrNotReady)
	}
	s, err := create(spec, ip)
	if err != nil {
		return agent.Sandbox{}, fmt.Errorf("sandboxnet: create sandbox %s (%s/%s): %w", spec.UID, spec.Namespace, spec.Name, err)
	}
	n.used[ip] = true
	n.byUID[spec.UID] = s
	return s.sb, nil
}

// DeleteSandbox は agent.SandboxAPI を満たす。
func (n *Network) DeleteSandbox(_ context.Context, uid string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	s, ok := n.byUID[uid]
	if !ok {
		return nil
	}
	if err := s.destroy(); err != nil {
		return fmt.Errorf("sandboxnet: delete sandbox %s: %w", uid, err)
	}
	delete(n.byUID, uid)
	delete(n.used, s.sb.IP)
	return nil
}

// ListSandboxes は agent.SandboxAPI を満たす。
func (n *Network) ListSandboxes(context.Context) ([]agent.Sandbox, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]agent.Sandbox, 0, len(n.byUID))
	for _, s := range n.byUID {
		out = append(out, s.sb)
	}
	return out, nil
}

// freeIP は、PodCIDR の中で、ネットワークのアドレス、最初のアドレス（ふつう Node が使う）、ブロードキャストの
// アドレスを除いて、まだ配っていない一番小さい IP を返す。
func (n *Network) freeIP() (netip.Addr, bool) {
	first := n.cidr.Addr().Next().Next()
	for ip := first; n.cidr.Contains(ip.Next()); ip = ip.Next() {
		if !n.used[ip] {
			return ip, true
		}
	}
	return netip.Addr{}, false
}

// hostInterface は、uid のサンドボックスの Node の側の veth の名前（15 文字まで）。
func hostInterface(uid string) string {
	h := fnv.New32a()
	h.Write([]byte(uid))
	return fmt.Sprintf("kd%08x", h.Sum32())
}

// create は、spec のサンドボックスを ip で作る。途中で失敗したら、作った分を消してからエラーを返す。
func create(spec agent.SandboxSpec, ip netip.Addr) (_ *sandbox, err error) {
	ns, err := newNamespace()
	if err != nil {
		return nil, fmt.Errorf("new network namespace: %w", err)
	}
	s := &sandbox{sb: agent.Sandbox{Spec: spec, IP: ip}, ns: ns, hostIf: hostInterface(spec.UID)}
	defer func() {
		if err != nil {
			err = errors.Join(err, s.destroy())
		}
	}()
	if err := s.wire(); err != nil {
		return nil, err
	}
	if err := s.listen(); err != nil {
		return nil, err
	}
	return s, nil
}

// onLockedThread は、新しい goroutine を1つの OS スレッドに固定して fn を呼ぶ。fn は、スレッドの network namespace を
// 元に戻せたかを返す。戻せなければスレッドの固定を外さずに goroutine を終え、Go の runtime にスレッドを捨てさせる
// （ほかの goroutine が違う namespace のスレッドで動かないように）。
func onLockedThread(fn func() (restored bool, err error)) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		restored, err := fn()
		if restored {
			runtime.UnlockOSThread()
		}
		done <- err
	}()
	return <-done
}

// switchBack は、スレッドの namespace を orig に戻し、戻せたかとエラーを返す。
func switchBack(orig netns.NsHandle, err error) (bool, error) {
	if restoreErr := netns.Set(orig); restoreErr != nil {
		return false, errors.Join(err, fmt.Errorf("restore network namespace: %w", restoreErr))
	}
	return true, err
}

// newNamespace は、名前のない network namespace を作り、その handle を返す。
func newNamespace() (netns.NsHandle, error) {
	ns := netns.None()
	err := onLockedThread(func() (bool, error) {
		orig, err := netns.Get()
		if err != nil {
			return true, err
		}
		defer orig.Close()
		ns, err = netns.New() // このスレッドが新しい namespace に入る
		return switchBack(orig, err)
	})
	return ns, err
}

// inNamespace は、s.ns に入れたスレッドで fn を呼ぶ。fn の中で開いたソケットは s.ns に残る。
func (s *sandbox) inNamespace(fn func() error) error {
	return onLockedThread(func() (bool, error) {
		orig, err := netns.Get()
		if err != nil {
			return true, err
		}
		defer orig.Close()
		if err := netns.Set(s.ns); err != nil {
			return true, err
		}
		return switchBack(orig, fn())
	})
}

// wire は、veth を作り、両側の IP と経路を置く。
func (s *sandbox) wire() error {
	pod, err := netlink.NewHandleAt(s.ns)
	if err != nil {
		return fmt.Errorf("netlink handle: %w", err)
	}
	defer pod.Close()

	attrs := netlink.NewLinkAttrs()
	attrs.Name = s.hostIf
	veth := &netlink.Veth{LinkAttrs: attrs, PeerName: podInterface, PeerNamespace: netlink.NsFd(int(s.ns))}
	if err := netlink.LinkAdd(veth); err != nil {
		return fmt.Errorf("add veth %s: %w", s.hostIf, err)
	}
	host, err := netlink.LinkByName(s.hostIf)
	if err != nil {
		return fmt.Errorf("find %s: %w", s.hostIf, err)
	}
	if err := netlink.AddrAdd(host, addr(Gateway)); err != nil {
		return fmt.Errorf("add %v to %s: %w", Gateway, s.hostIf, err)
	}
	if err := netlink.LinkSetUp(host); err != nil {
		return fmt.Errorf("set %s up: %w", s.hostIf, err)
	}

	lo, err := pod.LinkByName("lo")
	if err != nil {
		return fmt.Errorf("find lo: %w", err)
	}
	if err := pod.LinkSetUp(lo); err != nil {
		return fmt.Errorf("set lo up: %w", err)
	}
	eth, err := pod.LinkByName(podInterface)
	if err != nil {
		return fmt.Errorf("find %s: %w", podInterface, err)
	}
	if err := pod.AddrAdd(eth, addr(s.sb.IP)); err != nil {
		return fmt.Errorf("add %v to %s: %w", s.sb.IP, podInterface, err)
	}
	if err := pod.LinkSetUp(eth); err != nil {
		return fmt.Errorf("set %s up: %w", podInterface, err)
	}
	gw := net.IP(Gateway.AsSlice())
	routes := []*netlink.Route{
		{LinkIndex: eth.Attrs().Index, Dst: host32(Gateway), Scope: netlink.SCOPE_LINK},
		{LinkIndex: eth.Attrs().Index, Gw: gw},
	}
	for _, r := range routes {
		if err := pod.RouteAdd(r); err != nil {
			return fmt.Errorf("add route %v in the sandbox: %w", r, err)
		}
	}
	if err := netlink.RouteAdd(&netlink.Route{LinkIndex: host.Attrs().Index, Dst: host32(s.sb.IP), Scope: netlink.SCOPE_LINK}); err != nil {
		return fmt.Errorf("add route to %v: %w", s.sb.IP, err)
	}
	return nil
}

// listen は、Pod のポートで待ち受けを開き、Pod の名前を返すようにする。
func (s *sandbox) listen() error {
	name := s.sb.Spec.Namespace + "/" + s.sb.Spec.Name
	return s.inNamespace(func() error {
		for _, p := range s.sb.Spec.Ports {
			addr := net.JoinHostPort(s.sb.IP.String(), fmt.Sprint(p.Port))
			switch p.Protocol {
			case agent.ProtocolTCP:
				l, err := net.Listen("tcp4", addr)
				if err != nil {
					return fmt.Errorf("listen on tcp %s: %w", addr, err)
				}
				srv := &http.Server{Handler: nameHandler(name), ReadHeaderTimeout: 10 * time.Second}
				go srv.Serve(l) //nolint:errcheck // Close で終わる
				s.closers = append(s.closers, srv)
			case agent.ProtocolUDP:
				c, err := net.ListenPacket("udp4", addr)
				if err != nil {
					return fmt.Errorf("listen on udp %s: %w", addr, err)
				}
				go answerUDP(c, name)
				s.closers = append(s.closers, c)
			}
		}
		return nil
	})
}

func nameHandler(name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, name)
	})
}

// answerUDP は、c に届いたデータグラムに name を返す。c が閉じられたら終わる。
func answerUDP(c net.PacketConn, name string) {
	buf := make([]byte, 64*1024)
	reply := []byte(name + "\n")
	for {
		_, from, err := c.ReadFrom(buf)
		if err != nil {
			return
		}
		c.WriteTo(reply, from) //nolint:errcheck // 返せなくても次を待つ
	}
}

// destroy は、待ち受けを閉じ、veth を消し（中の eth0 と経路も消える）、namespace の handle を閉じる。
// 何度呼んでもよい。
func (s *sandbox) destroy() error {
	var errs []error
	for _, c := range s.closers {
		errs = append(errs, c.Close())
	}
	s.closers = nil
	if link, err := netlink.LinkByName(s.hostIf); err == nil {
		errs = append(errs, netlink.LinkDel(link))
	} else if !errors.As(err, new(netlink.LinkNotFoundError)) {
		errs = append(errs, err)
	}
	if s.ns.IsOpen() {
		errs = append(errs, s.ns.Close())
	}
	return errors.Join(errs...)
}

func addr(ip netip.Addr) *netlink.Addr {
	return &netlink.Addr{IPNet: host32(ip)}
}

func host32(ip netip.Addr) *net.IPNet {
	return &net.IPNet{IP: net.IP(ip.AsSlice()), Mask: net.CIDRMask(32, 32)}
}
