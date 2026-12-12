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

// expandArgs は、ひな形の {{名前}} を values の値に置き換える（パッケージの doc の「起動の引数」）。
func expandArgs(tmpl []string, values map[string]string) ([]string, error) {
	out := make([]string, 0, len(tmpl))
	for _, a := range tmpl {
		var unknown string
		s := placeholder.ReplaceAllStringFunc(a, func(m string) string {
			v, ok := values[strings.TrimSpace(m[2:len(m)-2])]
			if !ok {
				unknown = m
				return m
			}
			return v
		})
		if unknown != "" {
			return nil, fmt.Errorf("argument %q has an unknown placeholder %s: %w", a, unknown, domain.ErrInvalidArgument)
		}
		out = append(out, s)
	}
	return out, nil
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
