package process

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

var placeholder = regexp.MustCompile(`\{\{[^{}]*\}\}`)

// loopback は、ひな形の {{host:...}}、{{bind}}、{{advertise}} の既定の値。
const loopback = "127.0.0.1"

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

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// readyCheck は、ReadyURL に 2xx が返るかを確かめる関数を返す。ReadyURL が空なら nil を返す。
// roots が nil でなければ、https の証明書を roots で確かめる（nil ならシステムの CA）。
func readyCheck(raw string, roots *x509.CertPool) (func(context.Context) bool, error) {
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !isLoopback(u.Hostname()) {
		return nil, fmt.Errorf("ready URL %q must be http or https on localhost: %w", raw, domain.ErrInvalidArgument)
	}
	// localhost でも、環境変数のプロキシを通さない。
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots}}
	client := &http.Client{Transport: transport, Timeout: readyRequestLimit}
	return func(ctx context.Context) bool {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
		if err != nil {
			return false
		}
		resp, err := client.Do(req)
		if err != nil {
			return false
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		resp.Body.Close()
		return resp.StatusCode >= 200 && resp.StatusCode < 300
	}, nil
}

// waitReady は、ready が true を返すまで待つ。プロセスが先に終わるか、ReadyTimeout を過ぎるか、ctx が
// 終わったらエラーを返す。ready が nil なら待たない。
func (r *Runtime) waitReady(ctx context.Context, p *proc, ready func(context.Context) bool) error {
	if ready == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, r.cfg.ReadyTimeout)
	defer cancel()
	tick := time.NewTicker(readyInterval)
	defer tick.Stop()
	for {
		if ready(ctx) {
			return nil
		}
		select {
		case <-p.done:
			return errors.New("exited before it became ready")
		case <-ctx.Done():
			return fmt.Errorf("not ready within %s: %w", r.cfg.ReadyTimeout, ctx.Err())
		case <-tick.C:
		}
	}
}
