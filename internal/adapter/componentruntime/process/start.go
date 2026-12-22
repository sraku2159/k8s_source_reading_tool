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
	// readyNo は、まだ準備ができていない（つながらない、2xx でも 404 でも 403 でもない）。
	readyNo readyAnswer = iota
	// readyYes は、2xx が返った。
	readyYes
	// readyMissing は、404 か 403 が返った（コンポーネントにその口がない、または認可がその口を許していない）。
	// 古い kube-apiserver は /readyz を持たず、匿名の問い合わせは認可で 403 になる（v1.15 の system:public-info-viewer は
	// /healthz と /version だけを許す。https://github.com/kubernetes/kubernetes/blob/v1.15.0/plugin/pkg/auth/authorizer/rbac/bootstrappolicy/policy.go#L220-L222）。
	// 新しい kube-apiserver が起動の途中で 403 を返しても、/readyz と /healthz は同じロールで許されるので、予備も 403 になり
	// 準備ができたとはみなさない（https://github.com/kubernetes/kubernetes/blob/v1.16.0/plugin/pkg/auth/authorizer/rbac/bootstrappolicy/policy.go#L221-L223）。
	readyMissing
)

// readyProbe は、raw に問い合わせて readyAnswer を返す関数を返す。raw は http か https で localhost の URL にする。
// roots が nil でなければ、https の証明書を roots で確かめる（nil ならシステムの CA）。
func readyProbe(raw string, roots *x509.CertPool) (func(context.Context) readyAnswer, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !loopback.Is(u.Hostname()) {
		return nil, fmt.Errorf("ready URL %q must be http or https on localhost: %w", raw, domain.ErrInvalidArgument)
	}
	// localhost でも、環境変数のプロキシを通さない。
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots}}
	client := &http.Client{Transport: transport, Timeout: readyRequestLimit}
	return func(ctx context.Context) readyAnswer {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
		if err != nil {
			return readyNo
		}
		resp, err := client.Do(req)
		if err != nil {
			return readyNo
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		resp.Body.Close()
		return answerOf(resp.StatusCode)
	}, nil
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

// firstAnswering は、probes を順に問い合わせ、404 か 403（readyMissing）でない最初の答えで準備ができたかを返す関数を返す。
// どれも 404 か 403 なら、準備はできていないとする。probes が空なら nil を返す（準備の確認をしない）。
// ReadyURL の口がない古いバージョンのコンポーネントでは、ReadyFallbackURLs の URL の答えで決まる
// （docs/decisions/0035-version-differences.md）。
func firstAnswering(probes []func(context.Context) readyAnswer) func(context.Context) bool {
	if len(probes) == 0 {
		return nil
	}
	return func(ctx context.Context) bool {
		for _, p := range probes {
			if a := p(ctx); a != readyMissing {
				return a == readyYes
			}
		}
		return false
	}
}

// waitReady は、ready が true を返すまで待つ。プロセスが先に終わるか、ReadyTimeout を過ぎるか、ctx が
// 終わったらエラーを返す。ready が nil なら待たない。デバッガがプロセスを止めているあいだは、ReadyTimeout に数えない
// （起動の途中のブレークポイントで止まっているあいだに、時間切れで終わらせないため）。
func (r *Runtime) waitReady(ctx context.Context, p *proc, ready func(context.Context) bool) error {
	if ready == nil {
		return nil
	}
	tick := time.NewTicker(readyInterval)
	defer tick.Stop()
	left, last := r.cfg.ReadyTimeout, time.Now()
	for {
		if ready(ctx) {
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
