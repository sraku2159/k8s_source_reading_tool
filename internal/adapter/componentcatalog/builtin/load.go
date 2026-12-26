package builtin

import (
	_ "embed"
	"fmt"
	"maps"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// componentsYAML は、組み込みのコンポーネントの定義（api/catalog/v1/component.proto の ComponentCatalog を YAML で
// 書いたもの）。
//
//go:embed components.yaml
var componentsYAML []byte

// ControlPlane は、フェーズ1のコントロールプレーンと kube-proxy の定義を返す。起動の順番は etcd、kube-apiserver、
// kube-controller-manager と kube-scheduler と kube-proxy（local-up-cluster.sh と同じ）。呼ぶたびに新しい値を返す。組み込みの定義が
// 読めないのはプログラムのバグなので（テストで確かめる）、そのときは panic する。
func ControlPlane() []domain.ComponentDefinition {
	defs, err := Load(componentsYAML)
	if err != nil {
		panic(fmt.Sprintf("built-in components (components.yaml): %v", err))
	}
	return defs
}

// Load は、ComponentCatalog を YAML か JSON（protojson）で書いたファイルの中身を、定義に直す。知らない項目と、
// 知らない証明書の用途はエラーにする。定義の集まりの確かめ（名前、依存）は New がする。
func Load(b []byte) ([]domain.ComponentDefinition, error) {
	var c catalogv1.ComponentCatalog
	if err := catalogpb.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("components: %w", err)
	}
	out := make([]domain.ComponentDefinition, 0, len(c.GetComponents()))
	for _, p := range c.GetComponents() {
		d, err := fromProto(p)
		if err != nil {
			return nil, fmt.Errorf("components: %q: %w", p.GetName(), err)
		}
		out = append(out, d)
	}
	return out, nil
}

// 以下は、生成した型から定義への変換。I/O を持たず、空のリストは nil にする（Go で書いていたときの定義と同じ値に
// するため）。

func fromProto(p *catalogv1.ComponentDefinition) (domain.ComponentDefinition, error) {
	certs, err := fromProtoCertificates(p.GetCertificates())
	if err != nil {
		return domain.ComponentDefinition{}, err
	}
	targets, err := buildTargets(p.GetBuildTargets())
	if err != nil {
		return domain.ComponentDefinition{}, err
	}
	extra, err := extraArgs(p.GetExtraArgs())
	if err != nil {
		return domain.ComponentDefinition{}, err
	}
	env, err := launchEnv(p.GetEnv())
	if err != nil {
		return domain.ComponentDefinition{}, err
	}
	return domain.ComponentDefinition{
		Name:              domain.ComponentName(p.GetName()),
		Source:            domain.SourceName(p.GetSource()),
		Builder:           p.GetBuilder(),
		BuildTarget:       p.GetBuildTarget(),
		BuildTargets:      targets,
		Args:              nilIfEmpty(p.GetArgs()),
		ExtraArgs:         extra,
		Env:               env,
		DependsOn:         names(p.GetDependsOn()),
		ReadyURL:          p.GetReadyUrl(),
		ReadyFallbackURLs: nilIfEmpty(p.GetReadyFallbackUrls()),
		Certificates:      certs,
		Connections:       connections(p.GetConnections()),
		ProbeSet:          p.GetProbeSet(),
		LeaderElection:    leaderElection(p.GetLeaderElection()),
	}, nil
}

func buildTargets(in []*catalogv1.BuildTargetCandidate) ([]domain.Candidate[string], error) {
	var out []domain.Candidate[string]
	for _, p := range in {
		when, err := catalogpb.Conditions(p.GetConditions())
		if err != nil {
			return nil, fmt.Errorf("build target %q: %w", p.GetId(), err)
		}
		out = append(out, domain.Candidate[string]{ID: p.GetId(), When: when, Value: p.GetTarget()})
	}
	return out, nil
}

func extraArgs(in []*catalogv1.ExtraArgs) ([]domain.Candidate[domain.ExtraArgs], error) {
	var out []domain.Candidate[domain.ExtraArgs]
	for _, p := range in {
		when, err := catalogpb.Conditions(p.GetConditions())
		if err != nil {
			return nil, fmt.Errorf("extra args %q: %w", p.GetId(), err)
		}
		out = append(out, domain.Candidate[domain.ExtraArgs]{
			ID:    p.GetId(),
			When:  when,
			Value: domain.ExtraArgs{Args: nilIfEmpty(p.GetArgs()), Reason: p.GetReason()},
		})
	}
	return out, nil
}

func launchEnv(in []*catalogv1.LaunchEnv) ([]domain.Candidate[domain.LaunchEnv], error) {
	var out []domain.Candidate[domain.LaunchEnv]
	for _, p := range in {
		when, err := catalogpb.Conditions(p.GetConditions())
		if err != nil {
			return nil, fmt.Errorf("env %q: %w", p.GetId(), err)
		}
		out = append(out, domain.Candidate[domain.LaunchEnv]{
			ID:    p.GetId(),
			When:  when,
			Value: domain.LaunchEnv{Vars: nilIfEmptyMap(p.GetVars()), Reason: p.GetReason()},
		})
	}
	return out, nil
}

// defaultLostExitCodes は、定義に lost_exit_codes がないときの値。この項目ができる前に書いた定義も、前と同じ終了コードで
// 見分けるために使う。
var defaultLostExitCodes = []int32{1, 255}

func leaderElection(p *catalogv1.LeaderElection) *domain.LeaderElection {
	if p == nil {
		return nil
	}
	codes := p.GetLostExitCodes()
	if len(codes) == 0 {
		codes = defaultLostExitCodes
	}
	return &domain.LeaderElection{
		Lease:          domain.LeaseRef{Namespace: p.GetLease().GetNamespace(), Name: p.GetLease().GetName()},
		LostLog:        p.GetLostLog(),
		OtherLostLogs:  nilIfEmpty(p.GetOtherLostLogs()),
		LostExitCodes:  toInts(codes),
		LongPauseFlags: nilIfEmptyMap(p.GetLongPauseFlags()),
	}
}

func toInts(in []int32) []int {
	out := make([]int, len(in))
	for i, n := range in {
		out[i] = int(n)
	}
	return out
}

func fromProtoCertificates(in []*catalogv1.CertificateRequest) ([]domain.CertificateRequest, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make([]domain.CertificateRequest, 0, len(in))
	for _, c := range in {
		u := domain.CertificateUsage(c.GetUsage())
		if u != domain.CertificateServer && u != domain.CertificateClient {
			return nil, fmt.Errorf("certificate %q: unknown usage %q (want %q or %q): %w", c.GetName(), c.GetUsage(), domain.CertificateServer, domain.CertificateClient, domain.ErrInvalidArgument)
		}
		out = append(out, domain.CertificateRequest{
			Name:          c.GetName(),
			CommonName:    c.GetCommonName(),
			Organizations: nilIfEmpty(c.GetOrganizations()),
			DNSNames:      nilIfEmpty(c.GetDnsNames()),
			IPAddresses:   nilIfEmpty(c.GetIpAddresses()),
			Usage:         u,
		})
	}
	return out, nil
}

func names(in []string) []domain.ComponentName {
	if len(in) == 0 {
		return nil
	}
	out := make([]domain.ComponentName, len(in))
	for i, n := range in {
		out[i] = domain.ComponentName(n)
	}
	return out
}

func connections(in []*catalogv1.ComponentConnection) []domain.Connection {
	if len(in) == 0 {
		return nil
	}
	out := make([]domain.Connection, len(in))
	for i, c := range in {
		out[i] = domain.Connection{To: domain.ComponentName(c.GetTo()), Label: c.GetLabel()}
	}
	return out
}

func nilIfEmpty(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	return append([]string(nil), in...)
}

func nilIfEmptyMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	return maps.Clone(in)
}
