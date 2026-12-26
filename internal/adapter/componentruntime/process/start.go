package process

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/loopback"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

var placeholder = regexp.MustCompile(`\{\{[^{}]*\}\}`)

// loopbackAddr は、ひな形の {{host:...}}、{{bind}}、{{advertise}} のデフォルトの値。
const loopbackAddr = "127.0.0.1"

// expand は、s の中の {{名前}} を lookup で引いた値に置き換える。引けない名前があれば error を返す。
func expand(s string, lookup func(string) (string, bool)) (string, error) {
	var unknown string
	out := placeholder.ReplaceAllStringFunc(s, func(m string) string {
		v, ok := lookup(strings.TrimSpace(m[2 : len(m)-2]))
		if !ok {
			unknown = m
			return m
		}
		return v
	})
	if unknown != "" {
		return "", fmt.Errorf("%q has an unknown placeholder %s: %w", s, unknown, domain.ErrInvalidArgument)
	}
	return out, nil
}

// expandArgs は、ひな形の {{名前}} を lookup の値に置き換える（パッケージの doc の「起動の引数」）。
func expandArgs(tmpl []string, lookup func(string) (string, bool)) ([]string, error) {
	out := make([]string, 0, len(tmpl))
	for _, a := range tmpl {
		s, err := expand(a, lookup)
		if err != nil {
			return nil, fmt.Errorf("argument: %w", err)
		}
		out = append(out, s)
	}
	return out, nil
}

// expandRequests は、証明書の要求の DNSNames と IPAddresses のひな形を置き換え、IP アドレスは IPAddresses に、
// ほかは DNSNames に入れ、同じ値を1つにする（パッケージの doc の「起動の引数」）。ひな形のない要求は変えない。
func expandRequests(reqs []domain.CertificateRequest, lookup func(string) (string, bool)) ([]domain.CertificateRequest, error) {
	out := slices.Clone(reqs)
	for i, req := range reqs {
		var dns, ips []string
		for _, v := range slices.Concat(req.DNSNames, req.IPAddresses) {
			s, err := expand(v, lookup)
			if err != nil {
				return nil, fmt.Errorf("certificate %q: %w", req.Name, err)
			}
			if net.ParseIP(s) != nil {
				ips = appendNew(ips, s)
			} else {
				dns = appendNew(dns, s)
			}
		}
		out[i].DNSNames, out[i].IPAddresses = dns, ips
	}
	return out, nil
}

func appendNew(s []string, v string) []string {
	if slices.Contains(s, v) {
		return s
	}
	return append(s, v)
}

// settingsArgs は、設定値をフラグにする（パッケージの doc の「起動の引数」）。
func settingsArgs(s domain.Settings) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(s.Flags)) {
		out = append(out, "--"+name+"="+s.Flags[name])
	}
	if len(s.FeatureGates) > 0 {
		gates := make([]string, 0, len(s.FeatureGates))
		for _, name := range slices.Sorted(maps.Keys(s.FeatureGates)) {
			gates = append(gates, name+"="+strconv.FormatBool(s.FeatureGates[name]))
		}
		out = append(out, "--feature-gates="+strings.Join(gates, ","))
	}
	return out
}

// readyAnswer は、準備の確認の URL に1回問い合わせた結果。
type readyAnswer int

const (
	// readyNo は、まだ準備ができていない（時間内に答えない、2xx でも 404 でも 403 でもない）。
	readyNo readyAnswer = iota
	// readyYes は、2xx が返った。
	readyYes
	// readyMissing は、404 か 403 が返った（コンポーネントにその URL がない、または認可がその URL を許していない）。
	// 古い kube-apiserver は /readyz を持たず、匿名の問い合わせは認可で 403 になる（v1.15 の system:public-info-viewer は
	// /healthz と /version だけを許す。https://github.com/kubernetes/kubernetes/blob/v1.15.0/plugin/pkg/auth/authorizer/rbac/bootstrappolicy/policy.go#L220-L222）。
	// 新しい kube-apiserver が起動の途中で 403 を返しても、/readyz と /healthz は同じロールで許されるので、予備も 403 になり
	// 準備ができたとはみなさない（https://github.com/kubernetes/kubernetes/blob/v1.16.0/plugin/pkg/auth/authorizer/rbac/bootstrappolicy/policy.go#L221-L223）。
	readyMissing
	// readyRefused は、接続を拒否された（そのポートで待ち受けていない）。起動の途中か、コンポーネントにそのポートがない。
	readyRefused
)

// readyCheck は、準備の確認の URL 1つ。
type readyCheck struct {
	// port は、URL のポート。
	port string
	ask  func(context.Context) readyAnswer
}

// readiness は、起動したプロセス pid の準備ができたかを返す関数。
type readiness func(ctx context.Context, pid int) bool

// newReadyCheck は、raw に問い合わせる readyCheck を返す。raw は http か https で localhost の URL にする。
// roots が nil でなければ、https の証明書を roots で確かめる（nil ならシステムの CA）。
func newReadyCheck(raw string, roots *x509.CertPool) (readyCheck, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !loopback.Is(u.Hostname()) {
		return readyCheck{}, fmt.Errorf("ready URL %q must be http or https on localhost: %w", raw, domain.ErrInvalidArgument)
	}
	// localhost でも、環境変数のプロキシを通さない。
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots}}
	client := &http.Client{Transport: transport, Timeout: readyRequestLimit}
	ask := func(ctx context.Context) readyAnswer {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
		if err != nil {
			return readyNo
		}
		resp, err := client.Do(req)
		if errors.Is(err, syscall.ECONNREFUSED) {
			return readyRefused
		}
		if err != nil {
			return readyNo
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		resp.Body.Close()
		return answerOf(resp.StatusCode)
	}
	return readyCheck{port: portOf(u), ask: ask}, nil
}

// portOf は、u のポートを返す。書いていなければ、http と https のデフォルトのポートを返す。
func portOf(u *url.URL) string {
	switch {
	case u.Port() != "":
		return u.Port()
	case u.Scheme == "https":
		return "443"
	default:
		return "80"
	}
}

// answerOf は、HTTP の状態のコードを readyAnswer にする。
func answerOf(status int) readyAnswer {
	switch {
	case status >= 200 && status < 300:
		return readyYes
	case status == http.StatusNotFound, status == http.StatusForbidden:
		return readyMissing
	default:
		return readyNo
	}
}

// firstAnswering は、checks を順に問い合わせ、最初に答えたもので準備ができたかを決める関数を返す。404 と 403（readyMissing）、
// 接続の拒否（readyRefused）は答えとみなさず、次を試す。どれも答えなければ、準備はできていないとする。checks が空なら nil を返す
// （準備の確認をしない）。ReadyURL のパスやポートがない古いバージョンのコンポーネントでは、ReadyFallbackURLs の URL の応答で決まる
// （docs/decisions/0035-version-differences.md）。
//
// 接続の拒否は、起動の途中でも起きるので、そのあとの答えは次のように絞る。
//   - 拒否されたポートの URL は、もう試さない（問い合わせる間に待ち受けが始まると、同じポートの、確かめる内容の少ない URL の応答を使ってしまう）。
//   - 準備ができたとするのは、listens が、答えたポートで待ち受けているのは起動したプロセスだと確かめたときだけにする（前に
//     起動した別のプロセスの答えを使わないように）。拒否したポートで、もう待ち受けを始めていたら、次の問い合わせに任せる。
func firstAnswering(checks []readyCheck, listens func(pid int, port string) bool) readiness {
	if len(checks) == 0 {
		return nil
	}
	return func(ctx context.Context, pid int) bool {
		var refused []string
		for _, c := range checks {
			if slices.Contains(refused, c.port) {
				continue
			}
			switch c.ask(ctx) {
			case readyMissing:
			case readyRefused:
				refused = append(refused, c.port)
			case readyYes:
				opened := func(port string) bool { return listens(pid, port) }
				return len(refused) == 0 || (opened(c.port) && !slices.ContainsFunc(refused, opened))
			default:
				return false
			}
		}
		return false
	}
}

// waitReady は、p.ready が true を返すまで待つ。プロセスが先に終わるか、ReadyTimeout を過ぎるか、ctx が
// 終わったらエラーを返す。p.ready が nil なら待たない。デバッガがプロセスを止めているあいだは、ReadyTimeout に数えない
// （起動の途中のブレークポイントで止まっているあいだに、時間切れで終わらせないため）。
func (r *Runtime) waitReady(ctx context.Context, p *proc) error {
	if p.ready == nil {
		return nil
	}
	tick := time.NewTicker(readyInterval)
	defer tick.Stop()
	left, last := r.cfg.ReadyTimeout, time.Now()
	for {
		if p.ready(ctx, p.pid) {
			return nil
		}
		select {
		case <-p.done:
			return errors.New("exited before it became ready")
		case <-ctx.Done():
			return fmt.Errorf("not ready: %w", ctx.Err())
		case now := <-tick.C:
			if !tracingStopped(p.pid) {
				left -= now.Sub(last)
			}
			last = now
			if left <= 0 {
				return fmt.Errorf("not ready within %s: %w", r.cfg.ReadyTimeout, context.DeadlineExceeded)
			}
		}
	}
}

// tracingStopped は、プロセス pid をデバッガが止めているかを返す。読めなければ（Linux 以外、もう終わった）false。
func tracingStopped(pid int) bool {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	return err == nil && procState(stat) == 't'
}

// procState は、/proc/<pid>/stat の中身から状態の文字を返す（proc_pid_stat(5) の3つ目の項目）。形が違えば 0。
// 2つ目の項目の名前は括弧も空白も含みうるので、最後の閉じ括弧から数える。
func procState(stat []byte) byte {
	i := bytes.LastIndexByte(stat, ')')
	if i < 0 || i+2 >= len(stat) {
		return 0
	}
	return stat[i+2]
}
