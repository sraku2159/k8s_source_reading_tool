// Package process は port.ComponentRuntime の実装。バックエンドと同じマシンの中で、コンポーネントをビルドし、
// できたバイナリを子プロセスとして起動、停止する。プロセスグループとシグナルを使うので、Unix（マシンの中の Linux）で動かす。
//
// # ディレクトリ
//
// Config.Dir の下を次のように使う。
//
//	<Dir>/<コンポーネント>/builds/build-<乱数>/<バイナリ>  成功したビルドの複製（0005 の「決めたこと」の1）
//	<Dir>/<コンポーネント>/last-build.json                最後に成功したビルドの記録（複製のパス、設定値、時刻）
//	<Dir>/<コンポーネント>/data/                          コンポーネントのデータ（ResetData で消す）
//	<Dir>/<コンポーネント>/data-versions.json             データに書いたソースのバージョン（RecordDataWriter。ResetData で消す）
//	<Dir>/<コンポーネント>/                               プロセスの作業ディレクトリ
//	<Dir>/certs/                                          証明書（CertificateIssuer が書き出す）
//
// ビルドが成功すると、計画の Binary を builds の下の新しいディレクトリに複製し、Start と Restart はその複製を
// 起動する。複製は、最後に成功したビルドのものと、動いているプロセスが使っているものだけを残し、ほかは
// 次に成功したビルドのときに消す。
//
// 最後に成功したビルドの記録は last-build.json にも書き、New は残っていればそれを読み戻す。コンテナのエージェントが
// 起動し直しても（コンテナごとのボリュームは残る）、前のビルドの複製で起動でき、LastBuild は前の成功を返す（#385）。
// 記録が読めない、複製のパスがその builds の下でない、複製がないときは読み戻さず、ビルドしていない状態にする。
// 失敗したビルドは記録しない（起動し直したあとは、最後に成功したビルドの状態になる）。
//
// # 起動の引数
//
// 起動の引数は、定義の Args（domain.ComponentDefinition.Args）のひな形のプレースホルダーを置き換え、その後ろに
// ビルドのときの設定値（domain.Settings）を足したものにする。プレースホルダーは {{名前}} の形で、引数の中の
// どこに書いてもよい（例: --data-dir={{data}}、--cert-file={{certs}}/etcd.crt）。SetArgChanges で決めた変更は、ひな形を
// 埋める前に加える。その環境変数（domain.ArgChanges.Env）は、ひな形として読まずに、このプロセスの環境変数に足して渡す。
// 名前は次のとおり。
//
//	{{name}}   コンポーネントの名前
//	{{data}}   コンポーネントのデータのディレクトリ（絶対パス。起動の前に作り、ResetData で消す）
//	{{certs}}  証明書のディレクトリ（絶対パス。すべてのコンポーネントで共通）
//	{{host:<コンポーネント>}}  そのコンポーネントにつなぎに行くときのホスト（Config.Hosts。デフォルトは 127.0.0.1）
//	{{bind}}       待ち受けのアドレス（Config.BindAddress。デフォルトは 127.0.0.1）
//	{{advertise}}  ほかに知らせる自分の IP アドレス（Config.AdvertiseAddress。デフォルトは 127.0.0.1）
//
// デフォルトの値は、すべてのコンポーネントを1つのマシンに置く配置のもの。コンポーネントをコンテナに分けるときは、Hosts に
// コンテナの名前を、BindAddress に 0.0.0.0 を、AdvertiseAddress にコンテナの IP アドレスを渡す。
//
// 定義の Certificates の DNSNames と IPAddresses にも {{host:<コンポーネント>}} を書ける。置き換えた値は、
// IP アドレスなら IPAddresses に、そうでなければ DNSNames に入れ、同じ値は1つにする（デフォルトの 127.0.0.1 は
// IPAddresses に入る）。
//
// 知らない名前のプレースホルダーがあると、Start は domain.ErrInvalidArgument を返す。設定値は、Flags を
// 名前の順に --<名前>=<値> の形で、FeatureGates を --feature-gates=<名前>=true,<名前>=false の形（名前の順）で
// 足す。ひな形より後ろに置くので、同じフラグがひな形にあれば、後ろに足した設定値が勝つ。
// LoadedSettings は、動いているプロセスにこの形で渡した設定値を返す。
//
// # 準備の確認と停止
//
// Start は、定義の ReadyURL に 2xx が返るまで待ってから返る。ReadyURL は http か https で、localhost の
// アドレスに限る。https の証明書は、Config.Certificates が RootCAProvider を満たし（x509issuer は満たす）、
// その CA がすでにあればその CA で、そうでなければシステムの CA で確かめる。ReadyURL が空なら、プロセスを
// 起動できた時点で準備ができたとみなす。ReadyURL が 404 か 403 を返したときと、接続を拒否したときは、ReadyFallbackURLs を
// 書いた順に試し、最初の答えで決める（古いバージョンのコンポーネントに ReadyURL のパスやポートがないとき。
// docs/decisions/0035-version-differences.md）。接続の拒否は起動の途中でも起きるので、そのあとの答えは、起動したプロセスが
// そのポートで待ち受けているときだけ使う（firstAnswering）。待つ上限は Config.ReadyTimeout。
//
// StartHeld は、プロセスを最初の命令の前で待たせて返し（hold パッケージ、docs/decisions/0037-hold-at-start.md）、Release が
// 動かして準備の確認を待つ。Release を呼ばれなくても、Config.HoldLimit で動き出す。待たせられなければ、理由を実行の
// ログに残して、待たせずに起動する。
//
// 子プロセスは自分のプロセスグループで動かす。Stop は、プロセスグループに SIGTERM を送り、Config.StopTimeout の
// あいだに終わらなければ SIGKILL を送る。SIGKILL を送っても、ほかのプロセス（デバッガなど）が ptrace でアタッチしたままだと、
// プロセスは残る。Config.KillTimeout を過ぎても残っていれば、状態を domain.StateShuttingDown のままにし、アタッチしている
// プロセスを書いたエラーを返す。あとでなくなったら domain.StateStopped にする。プロセスが自分で終わったときは、状態を domain.StateFailed にし、その変化に
// 終了コード（domain.StateChange.Exit）を載せる。
// バックエンドを終えるときは Close で、動いているすべてのコンポーネントを止める。返す domain.Process の PID は、
// あとでデバッガをアタッチするのに使える。
//
// 定義の DependsOn のコンポーネントがこの Runtime で動いていなければ、Start は domain.ErrNotReady を返す。
// 確かめるのは、この Runtime が受け持つコンポーネント（Config.Components。空なら Catalog のすべて）への依存だけ。
// コンポーネントをコンテナに分けたとき、ほかのコンテナに置いたコンポーネントへの依存は、バックエンドの usecase.Cluster が
// 起動の順番（domain.StartOrder）で守るので、ここでは確かめない。
// 定義の Certificates があるときは、起動の前に Config.Certificates に証明書を書き出させる。
//
// # 証明書
//
// 証明書は Config.Certificates（CertificateIssuer）が作り、{{certs}} のディレクトリに書く。ディレクトリはすべての
// コンポーネントで共通なので、同じ Name の証明書はどのコンポーネントから頼んでも同じファイルを指す。本物の実装は x509issuer で、
// 定義からは --tls-cert-file={{certs}}/kube-apiserver.crt や --kubeconfig={{certs}}/admin.kubeconfig の形で指す。
//
// # ログと状態の変化
//
// ビルドのコマンドとプロセスの標準出力、標準エラー出力を行に分けて、それぞれビルドのログと実行のログにする。
// コンポーネントと種類ごとに新しい maxLogLines 行を残す。Logs と States の受信側が読まずにためた分が
// subscriberBuffer を超えると、超えた分を捨てる（コンポーネントの出力を止めないため）。
package process

import (
	"cmp"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process/hold"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/ptracer"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は、この実装の登録の名前。
const Name = "process"

const (
	// DefaultReadyTimeout は、Config.ReadyTimeout のデフォルト。DBG=1 でビルドした kube-apiserver でも足りる長さにする。
	DefaultReadyTimeout = 2 * time.Minute
	// DefaultStopTimeout は、Config.StopTimeout のデフォルト。
	DefaultStopTimeout = 10 * time.Second
	// DefaultKillTimeout は、Config.KillTimeout のデフォルト。大きなコンポーネントがメモリを返し終えるのに足りる長さにする。
	DefaultKillTimeout = 10 * time.Second
	// DefaultHoldLimit は、Config.HoldLimit のデフォルト。Delve を初めて入れる時間（delve.Config.StartTimeout の 2 分）と、
	// 大きいバイナリのデバッグ情報を読む時間より長くする。
	DefaultHoldLimit  = 5 * time.Minute
	readyInterval     = 200 * time.Millisecond
	readyRequestLimit = 2 * time.Second
	// waitDelay は、プロセスが終わったあと、出力のパイプを閉じるまで待つ長さ（exec.Cmd.WaitDelay）。
	waitDelay = 2 * time.Second
)

// CertificateIssuer は、定義の Certificates の証明書と鍵を dir に書き出す。ファイルの名前は実装が決める。
type CertificateIssuer interface {
	Issue(ctx context.Context, component domain.ComponentName, reqs []domain.CertificateRequest, dir string) error
}

// RootCAProvider は、CertificateIssuer のうち、自分の CA を準備の確認（https の ReadyURL）に信頼させるものが
// 満たす。dir は Issue に渡すのと同じディレクトリ。CA がまだなければ os.ErrNotExist を包んだエラーを返す。
// そのときと、Config.Certificates がこれを満たさないときは、システムの CA で確かめる。
type RootCAProvider interface {
	RootCAs(dir string) (*x509.CertPool, error)
}

// ErrNoCertificateIssuer は、証明書の要るコンポーネントを、Config.Certificates なしで起動しようとしたことを表す。
var ErrNoCertificateIssuer = errors.New("no certificate issuer is configured")

// Config は Runtime の設定。
type Config struct {
	// Dir はディレクトリの絶対パス。
	Dir string
	// Catalog は、管理するコンポーネントの定義。管理するコンポーネントは New のときに List で決め、起動の引数、証明書、
	// 準備の確認は、起動するたびに Get で読む（定義を読み直したら、次の起動から効く）。
	Catalog port.ComponentCatalog
	// Components は、この Runtime が受け持つ（このマシンやコンテナで起動する）コンポーネント。空なら Catalog のすべて。
	// Start が DependsOn を確かめるのは、この中のコンポーネントへの依存だけ（パッケージの doc の「準備の確認と停止」）。
	// コンポーネントをコンテナに分けるときに、コンテナのエージェントが置いたコンポーネント（-component）を渡す。
	Components []domain.ComponentName
	// Certificates は証明書の書き出し方。nil なら、証明書の要るコンポーネントは起動できない。
	Certificates CertificateIssuer
	// ReadyTimeout は準備ができるまで待つ上限、StopTimeout は SIGTERM のあと SIGKILL を送るまで待つ長さ。
	// 0 ならデフォルトの値を使う。
	ReadyTimeout time.Duration
	StopTimeout  time.Duration
	// KillTimeout は、SIGKILL のあと、プロセスがなくなるまで待つ上限。過ぎたら、Stop は待っている理由を書いたエラーを返す
	// （パッケージの doc の「準備の確認と停止」）。0 なら DefaultKillTimeout。
	KillTimeout time.Duration
	// HoldLimit は、StartHeld で待たせたプロセスが、Release を呼ばれなくても動き出すまでの長さ。0 なら DefaultHoldLimit。
	HoldLimit time.Duration
	// Hosts は、ひな形の {{host:<コンポーネント>}} の値。ない名前は 127.0.0.1。
	Hosts map[domain.ComponentName]string
	// BindAddress は {{bind}} の値、AdvertiseAddress は {{advertise}} の値。空なら 127.0.0.1。
	BindAddress      string
	AdvertiseAddress string
	// PlacedCertificates は、New が証明書のディレクトリ（{{certs}}）に置くファイル（ファイルの名前から中身）。
	// コンテナをまたいで1つの Kubernetes の認証局を使うときに、Mac で作った認証局とサービスアカウントの鍵を置く
	// （docs/decisions/0014-cluster-ca-across-boxes.md）。x509issuer は、置かれた認証局が新しいうちはそれを使い、
	// 各コンポーネントの証明書だけを作る。
	PlacedCertificates map[string][]byte
	// AfterBuild は、ビルドのコマンドが成功したあと、バイナリを取り込む前に呼ぶ（nil なら呼ばない）。out に
	// 書いたものはビルドのログに出る。error を返したらビルドの失敗にする。ビルドのコンテナで、ソースの Go のバージョンに合う
	// Delve を共有ボリュームに入れるのに使う（docs/decisions/0015-delve-in-shared-volume.md）。
	AfterBuild func(ctx context.Context, plan domain.BuildPlan, out io.Writer) error
}

type component struct {
	def domain.ComponentDefinition
	// buildMu はビルドを、procMu は起動、停止、データの削除を1つずつにする。止まっているコンポーネントの
	// ビルドは、終わるまで procMu も持つ。順番は buildMu、procMu、Runtime.mu。
	buildMu sync.Mutex
	procMu  sync.Mutex
	// dataMu は、データに書いたバージョンの記録（dataversions.go）の読み書きを1つずつにする。順番は procMu のあと。
	// 起動を待つあいだも記録を読めるよう、procMu とは分ける。
	dataMu sync.Mutex

	// ここから下は Runtime.mu で守る。
	state domain.ComponentState
	build domain.BuildStatus
	// binary と settings は、最後に成功したビルドの複製と設定値。binary が空なら、成功したビルドがない。
	binary   string
	settings domain.Settings
	// argChanges は、次の起動から定義の引数に加える変更（SetArgChanges）。
	argChanges domain.ArgChanges
	proc       *proc
	// starting は、起動したが、準備ができたか失敗したかをまだ決めていないプロセス（settleStart か stop まで）。先に終わって
	// proc が nil になっても残し、release が起動の失敗とその理由を流せるようにする。
	starting *proc
	logs     map[domain.LogKind][]domain.LogLine
}

// proc は起動したプロセス。stopping、unfinished、exited は Runtime.mu で守る。
type proc struct {
	// hold は、StartHeld で待たせたときの、動かす合図。待たせていなければ nil。
	hold *hold.Hold
	// ready は、準備ができたかを確かめる関数（newReadiness）。
	ready    readiness
	cmd      *exec.Cmd
	pid      int
	binary   string
	loaded   domain.Settings
	done     chan struct{}
	stopping bool
	// unfinished は、KillTimeout を過ぎても残っていたので、待つのをやめた理由。待つのをやめていなければ nil。
	unfinished error
	// exited は、プロセスがなくなったこと。done が閉じる少し前に true になる。
	exited bool
}

// Runtime は port.ComponentRuntime の実装。
type Runtime struct {
	cfg Config
	// components と local は New のあと変えない。local は Config.Components の集まりで、nil ならすべてを受け持つ。
	components map[domain.ComponentName]*component
	local      map[domain.ComponentName]bool

	mu        sync.Mutex
	stateSubs map[chan domain.StateChange]struct{}
	logSubs   map[*logSub]struct{}
}

var _ port.ComponentRuntime = (*Runtime)(nil)

// New は、cfg.Catalog のコンポーネントを管理する Runtime を返す。
func New(cfg Config) (*Runtime, error) {
	if !filepath.IsAbs(cfg.Dir) {
		return nil, fmt.Errorf("process runtime: dir %q is not absolute: %w", cfg.Dir, domain.ErrInvalidPath)
	}
	if cfg.Catalog == nil {
		return nil, fmt.Errorf("process runtime: no component catalog: %w", domain.ErrInvalidArgument)
	}
	if cfg.ReadyTimeout <= 0 {
		cfg.ReadyTimeout = DefaultReadyTimeout
	}
	if cfg.StopTimeout <= 0 {
		cfg.StopTimeout = DefaultStopTimeout
	}
	if cfg.KillTimeout <= 0 {
		cfg.KillTimeout = DefaultKillTimeout
	}
	if cfg.HoldLimit <= 0 {
		cfg.HoldLimit = DefaultHoldLimit
	}
	if err := placeCertificates(filepath.Join(cfg.Dir, "certs"), cfg.PlacedCertificates); err != nil {
		return nil, fmt.Errorf("process runtime: %w", err)
	}
	defs, err := cfg.Catalog.List(context.Background())
	if err != nil {
		return nil, fmt.Errorf("process runtime: list components: %w", err)
	}
	local, err := localComponents(defs, cfg.Components)
	if err != nil {
		return nil, fmt.Errorf("process runtime: %w", err)
	}
	r := &Runtime{
		cfg:        cfg,
		local:      local,
		components: make(map[domain.ComponentName]*component, len(defs)),
		stateSubs:  map[chan domain.StateChange]struct{}{},
		logSubs:    map[*logSub]struct{}{},
	}
	for _, d := range defs {
		c := &component{
			def:   d,
			state: domain.StateStopped,
			build: domain.BuildStatus{Phase: domain.BuildNone},
			logs:  map[domain.LogKind][]domain.LogLine{},
		}
		r.restoreLastBuild(c)
		r.components[d.Name] = c
	}
	return r, nil
}

// localComponents は、names の集まりを返す。names が空なら nil（すべてを受け持つ）。defs にない名前があれば
// domain.ErrNotFound を返す。
func localComponents(defs []domain.ComponentDefinition, names []domain.ComponentName) (map[domain.ComponentName]bool, error) {
	if len(names) == 0 {
		return nil, nil
	}
	local := make(map[domain.ComponentName]bool, len(names))
	for _, n := range names {
		if !slices.ContainsFunc(defs, func(d domain.ComponentDefinition) bool { return d.Name == n }) {
			return nil, fmt.Errorf("component %q is not in the catalog: %w", n, domain.ErrNotFound)
		}
		local[n] = true
	}
	return local, nil
}

// localDependencies は、deps のうち、local（nil ならすべて）が受け持つものを返す。ほかのコンテナに置いたものの順番は
// バックエンドが守る。
func localDependencies(deps []domain.ComponentName, local map[domain.ComponentName]bool) []domain.ComponentName {
	if local == nil {
		return deps
	}
	var out []domain.ComponentName
	for _, d := range deps {
		if local[d] {
			out = append(out, d)
		}
	}
	return out
}

func (r *Runtime) component(name domain.ComponentName) (*component, error) {
	c, ok := r.components[name]
	if !ok {
		return nil, fmt.Errorf("process runtime: component %q: %w", name, domain.ErrNotFound)
	}
	return c, nil
}

// restoreLastBuild は、ディレクトリに残した最後に成功したビルドの記録（lastbuild.go）があれば、c の最後に成功した
// ビルドにする。記録が使えないときは、理由をビルドのログに残し、ビルドしていない状態のままにする。
// New の中で、ほかから c が見える前に呼ぶ。
func (r *Runtime) restoreLastBuild(c *component) {
	b, ok, err := r.loadLastBuild(c.def.Name)
	if err != nil {
		r.log(c, domain.LogBuild, "ignore the record of the last successful build: "+err.Error())
		return
	}
	if !ok {
		return
	}
	c.binary = b.Binary
	c.settings = b.settings()
	c.build = domain.BuildStatus{Phase: domain.BuildSucceeded, Time: b.Time}
	r.log(c, domain.LogBuild, "use the last successful build: "+b.Binary)
}

func (r *Runtime) componentDir(name domain.ComponentName) string {
	return filepath.Join(r.cfg.Dir, string(name))
}

func (r *Runtime) dataDir(name domain.ComponentName) string {
	return filepath.Join(r.componentDir(name), "data")
}

func (r *Runtime) certsDir() string { return filepath.Join(r.cfg.Dir, "certs") }

// placedFile は、置く証明書のファイルの名前に使える形。パスの区切りを含めない。
var placedFile = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// placeCertificates は、files を dir に、所有者だけが読める権限で書く。
func placeCertificates(dir string, files map[string][]byte) error {
	if len(files) == 0 {
		return nil
	}
	for name := range files {
		if !placedFile.MatchString(name) {
			return fmt.Errorf("placed certificate file %q is not a plain file name: %w", name, domain.ErrInvalidArgument)
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for name, data := range files {
		if err := atomicfile.Write(filepath.Join(dir, name), data); err != nil {
			return err
		}
	}
	return nil
}

// placeholders は、name の起動の引数のひな形の値を引く関数を返す（パッケージの doc の「起動の引数」）。
func (r *Runtime) placeholders(name domain.ComponentName) func(string) (string, bool) {
	fixed := map[string]string{
		"name":      string(name),
		"data":      r.dataDir(name),
		"certs":     r.certsDir(),
		"bind":      cmp.Or(r.cfg.BindAddress, loopbackAddr),
		"advertise": cmp.Or(r.cfg.AdvertiseAddress, loopbackAddr),
	}
	return func(key string) (string, bool) {
		if v, ok := fixed[key]; ok {
			return v, true
		}
		if other, ok := strings.CutPrefix(key, "host:"); ok && other != "" {
			return cmp.Or(r.cfg.Hosts[domain.ComponentName(other)], loopbackAddr), true
		}
		return "", false
	}
}

// setState は r.mu を持った状態で呼ぶ。
func (r *Runtime) setState(c *component, st domain.ComponentState, reason string) {
	c.state = st
	r.notify(c, reason)
}

// Start は port.ProcessSupervisor を満たす。
func (r *Runtime) Start(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	c, err := r.component(name)
	if err != nil {
		return domain.Process{}, err
	}
	c.procMu.Lock()
	defer c.procMu.Unlock()
	return r.start(ctx, c)
}

// StartHeld は port.ProcessSupervisor を満たす。待たせ方は hold パッケージ（docs/decisions/0037-hold-at-start.md）。
func (r *Runtime) StartHeld(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	c, err := r.component(name)
	if err != nil {
		return domain.Process{}, err
	}
	c.procMu.Lock()
	defer c.procMu.Unlock()
	return r.create(ctx, c, true)
}

// Release は port.ProcessSupervisor を満たす。
func (r *Runtime) Release(ctx context.Context, name domain.ComponentName) error {
	c, err := r.component(name)
	if err != nil {
		return err
	}
	c.procMu.Lock()
	defer c.procMu.Unlock()
	return r.release(ctx, c)
}

// start は、待たせずに起動して、準備ができるまで待つ。c.procMu を持った状態で呼ぶ。
func (r *Runtime) start(ctx context.Context, c *component) (domain.Process, error) {
	p, err := r.create(ctx, c, false)
	if err != nil {
		return domain.Process{}, err
	}
	if err := r.release(ctx, c); err != nil {
		return domain.Process{}, err
	}
	return p, nil
}

// create は、最後に成功したビルドのプロセスを起動して返し、状態を initializing にする。held なら最初の命令の前で
// 待たせる。準備ができるまで待って状態を決めるのは release。もう起動していれば、そのプロセスを返す。
// c.procMu を持った状態で呼ぶ。
func (r *Runtime) create(ctx context.Context, c *component, held bool) (domain.Process, error) {
	name := c.def.Name
	r.mu.Lock()
	if p := c.proc; p != nil {
		unfinished := p.unfinished
		r.mu.Unlock()
		if unfinished != nil {
			return domain.Process{}, fmt.Errorf("process runtime: %q cannot start before it has stopped: %w", name, unfinished)
		}
		return processOf(name, p), nil
	}
	binary, settings, changes := c.binary, cloneSettings(c.settings), c.argChanges
	r.mu.Unlock()
	if binary == "" {
		return domain.Process{}, fmt.Errorf("process runtime: %q has no successful build: %w", name, domain.ErrNotReady)
	}
	def, err := r.cfg.Catalog.Get(ctx, name)
	if err != nil {
		return domain.Process{}, fmt.Errorf("process runtime: definition of %q: %w", name, err)
	}
	if err := r.checkDependencies(def); err != nil {
		return domain.Process{}, err
	}
	args, reqs, err := launchArgs(def, changes, settings, r.placeholders(name))
	if err != nil {
		return domain.Process{}, fmt.Errorf("process runtime: %q: %w", name, err)
	}
	if err := r.issueCertificates(ctx, def, reqs); err != nil {
		return domain.Process{}, err
	}
	ready, err := r.newReadiness(def)
	if err != nil {
		return domain.Process{}, fmt.Errorf("process runtime: %q: %w", name, err)
	}

	r.mu.Lock()
	// initializing を流す前に立てる（port.BuildRunner の LastBuild の doc）。
	c.build.StartedAfter = true
	r.setState(c, domain.StateInitializing, "")
	r.mu.Unlock()

	p, err := r.spawn(c, launchCommand{binary: binary, args: args, env: changes.Env}, settings, ready, held)
	if err != nil {
		return domain.Process{}, r.settleStart(c, nil, err)
	}
	return processOf(name, p), nil
}

// release は、create で起動したプロセスを（待たせていれば）動かし、準備ができるまで待って、状態を running か failed に
// する。待つあいだに失敗したら、プロセスを止める。呼ぶ前に終わっていても、同じく失敗にする。もう準備ができていれば何も
// しない。c.procMu を持った状態で呼ぶ。
func (r *Runtime) release(ctx context.Context, c *component) error {
	name := c.def.Name
	r.mu.Lock()
	p, st := c.starting, c.state
	r.mu.Unlock()
	if p == nil {
		if st == domain.StateRunning {
			return nil
		}
		return fmt.Errorf("process runtime: %q is not started (state %s): %w", name, st, domain.ErrNotReady)
	}
	if p.hold != nil {
		if err := p.hold.Release(); err != nil {
			r.logRun(c, "started before the attachments were ready: "+err.Error())
			if !errors.Is(err, hold.ErrNotHeld) {
				// 合図を書けなかった。上限まで待たせず、起動の失敗にする。
				return r.settleStart(c, p, r.abort(p, err))
			}
		}
	}
	if err := r.waitReady(ctx, p); err != nil {
		return r.settleStart(c, p, r.abort(p, err))
	}
	return r.settleStart(c, p, nil)
}

// abort は、起動の途中のプロセス p を止めて、理由 err を返す。止め終えられなければ、そのことも足し、p.unfinished に残す。
func (r *Runtime) abort(p *proc, err error) error {
	r.mu.Lock()
	p.stopping = true
	r.mu.Unlock()
	stopErr := r.terminate(context.Background(), p)
	r.mu.Lock()
	defer r.mu.Unlock()
	// 待つのをやめた直後に終わっていれば、止まったことにする。
	if stopErr == nil || p.exited {
		return err
	}
	p.unfinished = stopErr
	return errors.Join(err, stopErr)
}

func (r *Runtime) logRun(c *component, text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.log(c, domain.LogRun, text)
}

// SetArgChanges は port.LaunchArgs を満たす。
func (r *Runtime) SetArgChanges(_ context.Context, name domain.ComponentName, changes domain.ArgChanges) error {
	c, err := r.component(name)
	if err != nil {
		return err
	}
	if err := changes.Validate(); err != nil {
		return fmt.Errorf("process runtime: %q: %w", name, err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c.argChanges = changes.Clone()
	return nil
}

// launchArgs は、起動の引数のひな形に変更 changes を加え、証明書の求めと一緒に lookup で埋め、ビルドのときの設定値を
// 引数の後ろに足す。
// I/O を持たない。
func launchArgs(def domain.ComponentDefinition, changes domain.ArgChanges, settings domain.Settings, lookup func(string) (string, bool)) ([]string, []domain.CertificateRequest, error) {
	args, err := expandArgs(changes.Apply(def.Args), lookup)
	if err != nil {
		return nil, nil, err
	}
	reqs, err := expandRequests(def.Certificates, lookup)
	if err != nil {
		return nil, nil, err
	}
	return append(args, settingsArgs(settings)...), reqs, nil
}

// issueCertificates は、def が証明書を求めるときだけ、証明書のディレクトリに reqs の証明書を作る。
func (r *Runtime) issueCertificates(ctx context.Context, def domain.ComponentDefinition, reqs []domain.CertificateRequest) error {
	if len(def.Certificates) == 0 {
		return nil
	}
	if r.cfg.Certificates == nil {
		return fmt.Errorf("process runtime: %q needs certificates: %w", def.Name, ErrNoCertificateIssuer)
	}
	if err := os.MkdirAll(r.certsDir(), 0o700); err != nil {
		return fmt.Errorf("process runtime: %w", err)
	}
	if err := r.cfg.Certificates.Issue(ctx, def.Name, reqs, r.certsDir()); err != nil {
		return fmt.Errorf("process runtime: issue certificates for %q: %w", def.Name, err)
	}
	return nil
}

// newReadiness は、定義の ReadyURL と ReadyFallbackURLs で起動を確かめる関数を返す（firstAnswering）。ReadyURL が空なら
// nil を返す。https の URL は、証明書のディレクトリの CA で確かめる。
func (r *Runtime) newReadiness(def domain.ComponentDefinition) (readiness, error) {
	if def.ReadyURL == "" {
		if len(def.ReadyFallbackURLs) > 0 {
			return nil, fmt.Errorf("ready fallback URLs without a ready URL: %w", domain.ErrInvalidArgument)
		}
		return nil, nil
	}
	urls := append([]string{def.ReadyURL}, def.ReadyFallbackURLs...)
	checks := make([]readyCheck, 0, len(urls))
	for _, u := range urls {
		roots, err := r.readyRoots(u)
		if err != nil {
			return nil, err
		}
		c, err := newReadyCheck(u, roots)
		if err != nil {
			return nil, err
		}
		checks = append(checks, c)
	}
	return firstAnswering(checks, func(pid int, port string) bool { return listens(procDir, pid, port) }), nil
}

// settleStart は、起動の結果 err から c の状態を running か failed にし、failed ならエラーを返す。待つあいだにプロセスが
// 終わっていたら（c.proc が p でなくなっていたら）、失敗にする。起動できなかったときの p は nil。止め終えられなかった p は、
// stop と同じく、残っているものとして覚えたまま shutting-down にする。
func (r *Runtime) settleStart(c *component, p *proc, err error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	c.starting = nil
	if err == nil && c.proc != p {
		err = errors.New("exited right after it became ready")
	}
	if err != nil {
		remains := p != nil && c.proc == p
		if remains && p.unfinished != nil {
			r.setState(c, domain.StateShuttingDown, p.unfinished.Error())
			return fmt.Errorf("process runtime: start %q: %w", c.def.Name, err)
		}
		if remains {
			c.proc = nil
		}
		r.setState(c, domain.StateFailed, "start: "+err.Error())
		return fmt.Errorf("process runtime: start %q: %w", c.def.Name, err)
	}
	r.setState(c, domain.StateRunning, "")
	return nil
}

// readyRoots は、https の ReadyURL を確かめる CA を返す。Config.Certificates が RootCAProvider を満たし、
// CA がすでにあればその CA を、そうでなければ nil（システムの CA）を返す。
func (r *Runtime) readyRoots(readyURL string) (*x509.CertPool, error) {
	p, ok := r.cfg.Certificates.(RootCAProvider)
	if u, err := url.Parse(readyURL); !ok || err != nil || u.Scheme != "https" {
		return nil, nil
	}
	roots, err := p.RootCAs(r.certsDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("CA for the ready URL: %w", err)
	}
	return roots, nil
}

func processOf(name domain.ComponentName, p *proc) domain.Process {
	return domain.Process{Component: name, PID: p.pid, BinaryPath: p.binary}
}

func (r *Runtime) checkDependencies(def domain.ComponentDefinition) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, dep := range localDependencies(def.DependsOn, r.local) {
		if d, ok := r.components[dep]; !ok || d.state != domain.StateRunning {
			return fmt.Errorf("process runtime: %q depends on %q, which is not running: %w", def.Name, dep, domain.ErrNotReady)
		}
	}
	return nil
}

// launchCommand は、起動するバイナリと、引数と、このマシンの環境変数に足す環境変数（NAME=value）。
type launchCommand struct {
	binary    string
	args, env []string
}

// String は、実行のログに残す、シェルに貼れる形に近い1行を返す。
func (l launchCommand) String() string {
	return "$ " + strings.Join(slices.Concat(l.env, []string{l.binary}, l.args), " ")
}

// spawn は、l を自分のプロセスグループで起動し、終わるのを見張る goroutine を動かす。held なら最初の命令の前で
// 待たせる。待たせられなければ、理由をログに残して、待たせずに起動する。
func (r *Runtime) spawn(c *component, l launchCommand, settings domain.Settings, ready readiness, held bool) (*proc, error) {
	name := c.def.Name
	if err := os.MkdirAll(r.dataDir(name), 0o700); err != nil {
		return nil, err
	}
	stdout, stderr := r.newLineWriter(c, domain.LogRun), r.newLineWriter(c, domain.LogRun)
	r.logRun(c, l.String())
	command := func() *exec.Cmd {
		cmd := exec.Command(l.binary, l.args...)
		// 同じ名前が2つあれば、後ろのものが使われる（exec.Cmd.Env）。
		cmd.Env = append(os.Environ(), l.env...)
		cmd.Dir = r.componentDir(name)
		cmd.Stdout, cmd.Stderr = stdout, stderr
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.WaitDelay = waitDelay
		return cmd
	}
	p := &proc{binary: l.binary, loaded: settings, ready: ready, done: make(chan struct{})}
	if held {
		err := retryBusy(func() (err error) {
			p.cmd = command()
			p.hold, err = hold.Start(p.cmd, r.cfg.HoldLimit)
			return err
		})
		if err != nil {
			r.logRun(c, "start without waiting for the attachments: "+err.Error())
		}
	}
	if p.hold == nil {
		err := retryBusy(func() error {
			p.cmd = command()
			return p.cmd.Start()
		})
		if err != nil {
			return nil, err
		}
	}
	p.pid = p.cmd.Process.Pid
	r.mu.Lock()
	c.proc, c.starting = p, p
	r.mu.Unlock()
	go r.wait(c, p, stdout, stderr)
	return p, nil
}

// retryBusy は、start が ETXTBSY を返すあいだ、少し待って試し直す。書き終えた複製でも、別の goroutine の fork がまだ
// 書き込みの fd を持っていると ETXTBSY になる。
func retryBusy(start func() error) error {
	var err error
	for range 5 {
		if err = start(); !errors.Is(err, syscall.ETXTBSY) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
	return err
}

// wait は、プロセスが終わるまで待ち、残ったプロセスグループを止める。Stop を経ずに終わったら failed にし、stop が待つのを
// やめたあとに終わったら stopped にする。
func (r *Runtime) wait(c *component, p *proc, outputs ...*lineWriter) {
	err := p.cmd.Wait()
	if p.hold != nil {
		_ = p.hold.Release() // もう終わっている。待たせるために開いたファイルを閉じるだけ
	}
	// グループの先頭が終わっても、子が残っていることがある。
	_ = syscall.Kill(-p.pid, syscall.SIGKILL)
	for _, w := range outputs {
		w.Flush()
	}
	status := "exited"
	if err != nil {
		status += ": " + err.Error()
	}
	r.mu.Lock()
	r.log(c, domain.LogRun, status)
	p.exited = true
	switch {
	case c.proc != p:
	case p.unfinished != nil:
		c.proc = nil
		r.setState(c, domain.StateStopped, "")
	case !p.stopping:
		c.proc = nil
		c.state = domain.StateFailed
		exit := &domain.ProcessExit{Code: -1}
		if p.cmd.ProcessState != nil {
			exit.Code = p.cmd.ProcessState.ExitCode()
		}
		r.publish(domain.StateChange{Component: c.def.Name, State: c.state, Build: c.build, Time: time.Now(), Reason: status, Exit: exit})
	}
	r.mu.Unlock()
	close(p.done)
}

// terminate は、p のプロセスグループに SIGTERM を送り、StopTimeout のあいだに終わらないか ctx が終わったら
// SIGKILL を送って、終わるまで待つ。SIGKILL のあと KillTimeout を過ぎても終わらなければ、理由を書いたエラーを返す。
func (r *Runtime) terminate(ctx context.Context, p *proc) error {
	select {
	case <-p.done:
		return nil
	default:
	}
	_ = syscall.Kill(-p.pid, syscall.SIGTERM)
	timer := time.NewTimer(r.cfg.StopTimeout)
	defer timer.Stop()
	select {
	case <-p.done:
		return nil
	case <-timer.C:
	case <-ctx.Done():
	}
	_ = syscall.Kill(-p.pid, syscall.SIGKILL)
	limit := time.NewTimer(r.cfg.KillTimeout)
	defer limit.Stop()
	select {
	case <-p.done:
		return nil
	case <-limit.C:
		return unfinishedError(p.pid)
	}
}

// unfinishedError は、SIGKILL を送ったプロセス pid が残っている理由を返す。アタッチしているプロセスが受け取るまで、終わった
// プロセスは残り続ける（ptracer）。アタッチしているプロセスの名前と PID は、画面が文から読む（ui/src/pages/overview/unfinishedStops.ts）。
// 文を変えるときは、testdata/reasons.json と画面も直す（reasons_test.go）。
func unfinishedError(pid int) error {
	if t, ok := ptracer.Of(pid); ok {
		return fmt.Errorf("process %d was killed but does not go away until %s, which is attached to it with ptrace, exits: %w", pid, t, domain.ErrUnfinishedStop)
	}
	return fmt.Errorf("process %d was killed: %w", pid, domain.ErrUnfinishedStop)
}

// Stop は port.ProcessSupervisor を満たす。
func (r *Runtime) Stop(ctx context.Context, name domain.ComponentName) error {
	c, err := r.component(name)
	if err != nil {
		return err
	}
	c.procMu.Lock()
	defer c.procMu.Unlock()
	return r.stop(ctx, c)
}

// stop は c.procMu を持った状態で呼ぶ。待つのをやめてエラーを返したときも、もう一度呼べば続きを待つ。
func (r *Runtime) stop(ctx context.Context, c *component) error {
	r.mu.Lock()
	c.starting = nil
	p := c.proc
	if p == nil {
		r.mu.Unlock()
		return nil
	}
	p.stopping, p.unfinished = true, nil
	r.setState(c, domain.StateShuttingDown, "")
	r.mu.Unlock()
	err := r.terminate(ctx, p)
	r.mu.Lock()
	defer r.mu.Unlock()
	// 待つのをやめた直後に終わっていれば、止まったことにする（wait はもう unfinished を見ない）。
	if err != nil && !p.exited {
		p.unfinished = err
		r.setState(c, domain.StateShuttingDown, err.Error())
		return fmt.Errorf("process runtime: stop %q: %w", c.def.Name, err)
	}
	if c.proc == p {
		c.proc = nil
	}
	r.setState(c, domain.StateStopped, "")
	return nil
}

// Restart は port.ProcessSupervisor を満たす。
func (r *Runtime) Restart(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	c, err := r.component(name)
	if err != nil {
		return domain.Process{}, err
	}
	c.procMu.Lock()
	defer c.procMu.Unlock()
	r.mu.Lock()
	built := c.binary != ""
	r.mu.Unlock()
	if !built {
		return domain.Process{}, fmt.Errorf("process runtime: %q has no successful build: %w", name, domain.ErrNotReady)
	}
	if err := r.stop(ctx, c); err != nil {
		return domain.Process{}, err
	}
	return r.start(ctx, c)
}

// Close は、動いているすべてのコンポーネントを止め、止め終えられなかったもののエラーを返す。バックエンドを終えるときに呼ぶ。
// 子プロセスは自分のプロセスグループで動くので、呼ばずにバックエンドが終わると残る。
func (r *Runtime) Close() error {
	var wg sync.WaitGroup
	errs := make([]error, len(r.components))
	for i, c := range slices.Collect(maps.Values(r.components)) {
		wg.Go(func() {
			c.procMu.Lock()
			defer c.procMu.Unlock()
			errs[i] = r.stop(context.Background(), c)
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// State は port.ProcessSupervisor を満たす。
func (r *Runtime) State(_ context.Context, name domain.ComponentName) (domain.ComponentState, error) {
	c, err := r.component(name)
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return c.state, nil
}

// Running は port.ProcessSupervisor を満たす。
func (r *Runtime) Running(_ context.Context, name domain.ComponentName) (domain.Process, error) {
	c, err := r.component(name)
	if err != nil {
		return domain.Process{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if c.proc == nil || (c.state != domain.StateRunning && c.state != domain.StateInitializing) {
		return domain.Process{}, fmt.Errorf("process runtime: %q is not running: %w", name, domain.ErrNotReady)
	}
	return processOf(name, c.proc), nil
}

// LoadedSettings は port.ProcessSupervisor を満たす。
func (r *Runtime) LoadedSettings(_ context.Context, name domain.ComponentName) (domain.Settings, error) {
	c, err := r.component(name)
	if err != nil {
		return domain.Settings{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if c.state != domain.StateRunning || c.proc == nil {
		return domain.Settings{}, fmt.Errorf("process runtime: %q is not running: %w", name, domain.ErrNotReady)
	}
	return cloneSettings(c.proc.loaded), nil
}

// ResetData は port.DataResetter を満たす。
func (r *Runtime) ResetData(_ context.Context, name domain.ComponentName) error {
	c, err := r.component(name)
	if err != nil {
		return err
	}
	c.procMu.Lock()
	defer c.procMu.Unlock()
	r.mu.Lock()
	running := c.proc != nil
	r.mu.Unlock()
	if running {
		return fmt.Errorf("process runtime: %q is running: %w", name, domain.ErrNotReady)
	}
	c.dataMu.Lock()
	defer c.dataMu.Unlock()
	dir := r.dataDir(name)
	for _, path := range []string{dir, r.dataVersionsPath(name)} {
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("process runtime: remove data of %q: %w", name, err)
		}
	}
	r.mu.Lock()
	r.log(c, domain.LogRun, "data removed: "+dir)
	r.mu.Unlock()
	return nil
}

func cloneSettings(s domain.Settings) domain.Settings {
	return domain.Settings{Flags: maps.Clone(s.Flags), FeatureGates: maps.Clone(s.FeatureGates)}
}
