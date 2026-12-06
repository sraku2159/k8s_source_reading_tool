package usecase

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ProvisionerConfig は Provisioner を組み立てる入力。
type ProvisionerConfig struct {
	Environment port.Environment
	// Report は、手順の進み具合を受け取る。Mac の側では UI のバックエンドがまだ動いていないので、
	// 呼び出し側（起動用のコマンドなど）が端末に出すなどして示す。nil なら何もしない。
	Report func(ProgressEvent)
}

// Provisioner は、Mac の側で実行環境を用意するユースケース（要件の「実行環境を選ぶと、その環境を自動で用意します」）。
// マシンを作り、ツールを入れ、マシンの中でバックエンドを起動し、UI を Mac のブラウザから開けるアドレスを返す。
// ソースコードの取得、ビルド、起動は、マシンの中のバックエンドが Cluster で行う
// （docs/decisions/0002-provisioning-and-cluster.md）。
type Provisioner struct {
	env    port.Environment
	report func(ProgressEvent)
}

// NewProvisioner は Provisioner を返す。Environment がなければ error を返す。
func NewProvisioner(cfg ProvisionerConfig) (*Provisioner, error) {
	if cfg.Environment == nil {
		return nil, fmt.Errorf("provisioner: missing Environment")
	}
	report := cfg.Report
	if report == nil {
		report = func(ProgressEvent) {}
	}
	return &Provisioner{env: cfg.Environment, report: report}, nil
}

// Provision は、def のマシンを作り、ツールを順に入れ、バックエンドを起動して、UI を開くアドレス（host:port）を返す。
// どれかの手順に失敗したら、そこで止める。すでに同じ仕様のマシンがあり、ツールが入り、バックエンドが動いていれば、
// 何も変えずに成功する（Environment.Create、`mise install`、def.Backend.Start が、どれも済んでいれば何もしないため）。
func (p *Provisioner) Provision(ctx context.Context, def domain.ProvisionDefinition) (string, error) {
	for _, tool := range def.Tools {
		if tool.Name == "" || tool.Version == "" {
			return "", fmt.Errorf("provision: tool %+v needs both a name and a version", tool)
		}
	}
	if len(def.Backend.Start.Args) == 0 || def.Backend.Port <= 0 {
		return "", fmt.Errorf("provision: backend needs a start command and a port, got %+v", def.Backend)
	}
	report := func(e ProgressEvent) error { p.report(e); return nil }

	if err := runStep(report, StepCreateMachine, def.Machine.Name, func() error {
		return p.env.Create(ctx, def.Machine)
	}); err != nil {
		return "", err
	}
	for _, tool := range def.Tools {
		if err := runStep(report, StepInstallTool, tool.Name+"@"+tool.Version, func() error {
			return p.exec(ctx, tool.InstallCommand())
		}); err != nil {
			return "", err
		}
	}
	if err := runStep(report, StepStartBackend, strings.Join(def.Backend.Start.Args, " "), func() error {
		return p.exec(ctx, def.Backend.Start)
	}); err != nil {
		return "", err
	}
	var addr string
	err := runStep(report, StepExposeUI, strconv.Itoa(def.Backend.Port), func() error {
		var err error
		addr, err = p.env.Address(ctx, def.Backend.Port)
		return err
	})
	return addr, err
}

// exec は実行環境の中でコマンドを実行する。0 以外の終了コードは、出力の末尾を添えて error にする。
// cmd に Stdout や Stderr があれば、そちらにも書く。
func (p *Provisioner) exec(ctx context.Context, cmd domain.Command) error {
	out := &tailBuffer{limit: 2048}
	cmd.Stdout = teeWriter(cmd.Stdout, out)
	cmd.Stderr = teeWriter(cmd.Stderr, out)
	code, err := p.env.Exec(ctx, cmd)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("%s exited with code %d: %s", strings.Join(cmd.Args, " "), code, strings.TrimSpace(out.String()))
	}
	return nil
}

func teeWriter(w io.Writer, tail *tailBuffer) io.Writer {
	if w == nil {
		return tail
	}
	return io.MultiWriter(tail, w)
}

// tailBuffer は、書かれた内容のうち末尾の limit バイトだけを残す。
// 実行環境のコマンドは別の goroutine から書くことがあるので、ロックで守る。
type tailBuffer struct {
	mu    sync.Mutex
	limit int
	buf   []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if over := len(b.buf) - b.limit; over > 0 {
		b.buf = slices.Delete(b.buf, 0, over)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}
