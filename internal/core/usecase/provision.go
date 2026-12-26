package usecase

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ProvisionerConfig は Provisioner を組み立てる入力。
type ProvisionerConfig struct {
	// Environments は、Box の提供者の名前（domain.Box.Provider）から、その実装へ。
	Environments map[string]port.Environment
	// Credentials は、起動のたびに各 Box のエージェントの証明書と鍵を発行する（docs/decisions/0010-agent-api.md）。
	Credentials port.AgentCredentialIssuer
	// Kubernetes は、コンポーネントとバックエンドの Box に置く Kubernetes の認証局と共有の鍵を返す
	// （docs/decisions/0014-cluster-ca-across-boxes.md）。
	Kubernetes port.KubernetesCredentialSource
	// Report は、手順の進み具合を受け取る。Mac の側では UI のバックエンドがまだ動いていないので、
	// 呼び出し側（起動用のコマンドなど）が端末に出すなどして示す。nil なら何もしない。
	Report func(ProgressEvent)
}

// Provisioner は、Mac の側で構成の Box を用意するユースケース（要件の「実行環境を選ぶと、その環境を自動で用意します」）。
// 構成の定義の Box を提供者ごとに作り、各 Box のエージェントへのつなぎ先と、UI を Mac のブラウザから開けるアドレスを返す。
// ソースコードの取得、ビルド、起動は、バックエンドがエージェント越しに行う
// （docs/decisions/0006-runtime-topology.md の「決めたこと」の3）。
type Provisioner struct {
	envs        map[string]port.Environment
	credentials port.AgentCredentialIssuer
	kubernetes  port.KubernetesCredentialSource
	report      func(ProgressEvent)
}

// NewProvisioner は Provisioner を返す。Box の提供者が1つもないか、nil の提供者があるか、Credentials か Kubernetes が
// なければ error を返す。
func NewProvisioner(cfg ProvisionerConfig) (*Provisioner, error) {
	if len(cfg.Environments) == 0 {
		return nil, fmt.Errorf("provisioner: missing Environments")
	}
	if cfg.Credentials == nil {
		return nil, fmt.Errorf("provisioner: missing Credentials")
	}
	if cfg.Kubernetes == nil {
		return nil, fmt.Errorf("provisioner: missing Kubernetes")
	}
	for name, env := range cfg.Environments {
		if env == nil {
			return nil, fmt.Errorf("provisioner: Environments[%q] is nil", name)
		}
	}
	report := cfg.Report
	if report == nil {
		report = func(ProgressEvent) {}
	}
	return &Provisioner{envs: maps.Clone(cfg.Environments), credentials: cfg.Credentials, kubernetes: cfg.Kubernetes, report: report}, nil
}

// Provision は、def の Box を提供者ごとに（提供者の名前の順に）作り、すべての Box のエージェントへのつなぎ先と UI の
// アドレスを返す。定義が domain.RuntimeDefinition.Validate を通らないか、組み立てていない提供者の Box があれば、
// 何も作らずに error を返す。どれかの提供者が失敗したら、そこで止める（作った Box は残すので、Destroy で消す）。
// すでに同じ定義の Box があれば、作り直さずに成功する（port.Environment.Create）。
// 各 Box のエージェントの証明書と鍵は、呼ぶたびに新しい認証局で発行し直して、提供者に渡す。コンポーネントか
// バックエンドを置いた Box には、Kubernetes の認証局と共有の鍵（ProvisionerConfig.Kubernetes）も渡す。
func (p *Provisioner) Provision(ctx context.Context, def domain.RuntimeDefinition) (domain.Endpoints, error) {
	sets, err := p.boxSets(def)
	if err != nil {
		return domain.Endpoints{}, err
	}
	creds, err := p.credentials.Issue(ctx, def)
	if err != nil {
		return domain.Endpoints{}, fmt.Errorf("provision: issue agent credentials: %w", err)
	}
	kube, err := p.kubernetes.Files(ctx, def)
	if err != nil {
		return domain.Endpoints{}, fmt.Errorf("provision: kubernetes credentials: %w", err)
	}
	for name := range kube {
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
			return domain.Endpoints{}, fmt.Errorf("provision: kubernetes credential file name %q must be a plain file name", name)
		}
	}
	for i := range sets {
		sets[i].Credentials = map[string]domain.AgentCredentials{}
		for _, b := range sets[i].Boxes {
			c, ok := creds[b.Name]
			if !ok {
				return domain.Endpoints{}, fmt.Errorf("provision: no agent credentials for box %q", b.Name)
			}
			if needsKubernetes(b) {
				c.Kubernetes = maps.Clone(kube)
			}
			sets[i].Credentials[b.Name] = c
		}
	}
	report := func(e ProgressEvent) error { p.report(e); return nil }
	out := domain.Endpoints{Agents: map[string]string{}}
	for _, set := range sets {
		if err := runStep(report, StepCreateBoxes, setTarget(set), func() error {
			ep, err := p.envs[set.Provider].Create(ctx, set)
			if err != nil {
				return err
			}
			for _, b := range set.Boxes {
				addr, ok := ep.Agents[b.Name]
				if !ok || addr == "" {
					return fmt.Errorf("provider %q returned no agent endpoint for box %q", set.Provider, b.Name)
				}
				out.Agents[b.Name] = addr
			}
			if set.UIPort != 0 {
				if ep.UI == "" {
					return fmt.Errorf("provider %q returned no UI address", set.Provider)
				}
				out.UI = ep.UI
			}
			return nil
		}); err != nil {
			return domain.Endpoints{}, err
		}
	}
	return out, nil
}

// Destroy は、def の Box とネットワークを提供者ごとに削除する。scope が domain.DestroyWithData ならボリューム（保存した
// データを含む）も削除する。ある提供者が失敗しても残りの提供者の削除を続け、失敗をまとめて返す。定義が Validate を
// 通らないか、組み立てていない提供者の Box があれば、何も消さない。
func (p *Provisioner) Destroy(ctx context.Context, def domain.RuntimeDefinition, scope domain.DestroyScope) error {
	sets, err := p.boxSets(def)
	if err != nil {
		return err
	}
	report := func(e ProgressEvent) error { p.report(e); return nil }
	var errs []error
	for _, set := range sets {
		errs = append(errs, runStep(report, StepDestroyBoxes, setTarget(set), func() error {
			return p.envs[set.Provider].Destroy(ctx, set, scope)
		}))
	}
	return errors.Join(errs...)
}

// boxSets は、def を確かめ、提供者ごとの Box の組を返す。
func (p *Provisioner) boxSets(def domain.RuntimeDefinition) ([]domain.BoxSet, error) {
	if err := def.Validate(); err != nil {
		return nil, fmt.Errorf("provision: %w", err)
	}
	sets := def.BoxSets()
	for _, set := range sets {
		if _, ok := p.envs[set.Provider]; !ok {
			return nil, fmt.Errorf("provision: box provider %q is not configured (have %q): %w",
				set.Provider, slices.Sorted(maps.Keys(p.envs)), domain.ErrInvalidArgument)
		}
	}
	return sets, nil
}

// needsKubernetes は、b にコンポーネントかバックエンドが置かれているかを返す。
func needsKubernetes(b domain.Box) bool {
	return slices.ContainsFunc(b.Workloads, func(w domain.Workload) bool {
		return w.Kind == domain.WorkloadComponent || w.Kind == domain.WorkloadBackend
	})
}

// setTarget は、進み具合に出す組の名前（提供者: Box,...）を返す。
func setTarget(set domain.BoxSet) string {
	names := make([]string, len(set.Boxes))
	for i, b := range set.Boxes {
		names[i] = b.Name
	}
	return set.Provider + ": " + strings.Join(names, ",")
}
