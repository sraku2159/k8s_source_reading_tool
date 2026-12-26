package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"
)

// ComponentName はコンポーネントの名前（例: kube-apiserver）。
type ComponentName string

// ComponentDefinition は、コンポーネントを1つ組み込むための定義。
// 試験用のコンポーネントは、この定義を1つ足すだけで全体図、ビルド、起動、追跡までが動く形にする
// （要件の「拡張性の受入条件」）。
type ComponentDefinition struct {
	Name ComponentName
	// Source は、ビルドに使うソースコードの名前（SourceDefinition.Name）。
	Source SourceName
	// Builder は、ビルドの方法（port.Builder）の名前。
	Builder string
	// BuildTarget は、ビルドの方法に渡すビルドの対象（例: Kubernetes の make WHAT= に渡す cmd/kube-apiserver）。
	// 形はビルドの方法ごとに決める。
	BuildTarget string
	// BuildTargets は、ビルドの対象がバージョンで違うときに、BuildTarget の代わりに使う候補（ChooseBuildTarget）。ビルドする前に
	// 決めるので、条件にはソースのファイルの事実（FactFile）だけを使う。
	BuildTargets []Candidate[string]
	// Args は起動の引数のひな形。
	Args []string
	// ExtraArgs は、バイナリに合わせて起動するとき（LaunchFitted）に、条件が成り立てば Args の後ろに足す引数（FitArgs）。
	ExtraArgs []Candidate[ExtraArgs]
	// Env は、条件が成り立てば渡す環境変数（FitEnv）。引数の渡し方（LaunchMode）によらず渡す。起動オプションを調べるために
	// バイナリを実行するとき（FactFlag など）にも渡す。
	Env []Candidate[LaunchEnv]
	// DependsOn は、先に起動しておく必要があるコンポーネント。
	DependsOn []ComponentName
	// ReadyURL は、準備ができたかを確かめる URL。
	ReadyURL string
	// ReadyFallbackURLs は、ReadyURL が 404 か 403 を返したとき（そのパスがない、または認可が許していないとき）と、接続を拒否したとき
	// （そのポートで待ち受けていないとき）に、順に試す URL。古いバージョンのコンポーネントに ReadyURL のパスやポートがないときに使う
	// （docs/decisions/0035-version-differences.md）。接続を拒否されたあとの答えは、起動したプロセスのものだと確かめてから使う。
	// ReadyURL が空なら空にする。
	ReadyFallbackURLs []string
	// Certificates は、起動に要る証明書。
	Certificates []CertificateRequest
	// Connections は、全体図に描くほかのコンポーネントへのつながり。
	Connections []Connection
	// ProbeSet は、観測する箇所の定義への参照。
	ProbeSet string
	// LeaderElection は、コンポーネントが leader election に加わるときの情報。加わらないコンポーネントでは nil。
	LeaderElection *LeaderElection
}

// LeaderElection は、leader election に加わるコンポーネントを道具が扱うための情報
// （docs/experiments/0005-breakpoint-lease.md の「実機で試したあとに選んだ案」）。
//   - 起動する前にロック（Lease）を消す。kube-controller-manager は終わるときに Lease を手放さないので、消さないと
//     起動し直したプロセスは古い Lease の期限が切れるまで待つ（リースの期間を延ばす案B では最大で期間いっぱい）。
//   - Delve で止めているあいだにリーダーを失って自分で終わったら（LostLogs のどれかを含むログと、LostExitCodes のどれか）、起動し直して
//     トレースにマーク（RestartMark）を残す（案C）。
//   - Delve で長く止めたい人のために、リースの期間を延ばす設定値（LongPauseFlags）を、設定のページから1回で
//     入れられるようにする（案B）。デフォルトの設定は変えない。
type LeaderElection struct {
	// Lease は、コンポーネントがリーダーを取るのに使うロックの場所。
	Lease LeaseRef
	// LostLog は、リーダーを失って終わるときに動いているあいだのログ（LogRun）に出る文。大文字と小文字を区別せずに、
	// ログの行に含まれるかで見分ける（例: kube-scheduler の "Leaderelection lost"、kube-controller-manager の
	// "leaderelection lost/stopped" は、どちらも "leaderelection lost" で見分けられる）。
	LostLog string
	// OtherLostLogs は、バージョンによって文が違うときの、LostLog のほかの文（例: v1.15 以前の kube-scheduler の "lost master"）。
	OtherLostLogs []string
	// LostExitCodes は、リーダーを失って自分で終わるときの終了コード（ProcessExit.Code）。バージョンによって違うことがあるので、
	// どれか1つで終われば、リーダーを失ったとみなす（ログの文も要る）。1つ以上要る。
	LostExitCodes []int
	// LongPauseFlags は、Delve のブレークポイントで長く止めたいときに入れる設定値（設定値の名前から値へ。名前は
	// "--" を付けない）。例: leader-elect-lease-duration に 3600s。なければ nil（設定のページにボタンを出さない）。
	LongPauseFlags map[string]string
}

// LostLogs は、リーダーを失って終わるときのログの文をすべて返す。どれか1つを含めば、リーダーを失ったとみなす。
func (e LeaderElection) LostLogs() []string {
	return append([]string{e.LostLog}, e.OtherLostLogs...)
}

// LeaseRef は、leader election のロックの場所。いまのバージョンのロックは Lease（coordination.k8s.io）で、v1.19 以前は
// 同じ Namespace と Name の Endpoints も使う（port.LeaseRemover）。
type LeaseRef struct {
	Namespace string
	Name      string
}

// Validate は、Namespace と Name がどちらも空でないことを確かめる。
func (r LeaseRef) Validate() error {
	if r.Namespace == "" || r.Name == "" {
		return fmt.Errorf("lease %q/%q needs both a namespace and a name: %w", r.Namespace, r.Name, ErrInvalidArgument)
	}
	return nil
}

// CertificateUsage は証明書の用途。
type CertificateUsage string

const (
	CertificateServer CertificateUsage = "server"
	CertificateClient CertificateUsage = "client"
)

// CertificateRequest は、コンポーネントが要る証明書の内容。
type CertificateRequest struct {
	Name          string
	CommonName    string
	Organizations []string
	DNSNames      []string
	IPAddresses   []string
	Usage         CertificateUsage
}

// Connection は全体図のつながり。
type Connection struct {
	To    ComponentName
	Label string
}

// ValidateCatalog は、コンポーネントの定義の集まりが組み込める形になっているかを確かめる。
// 名前が空でなく重ならないこと、DependsOn と Connections が定義済みの名前を指すこと、
// DependsOn に循環がないことを確かめる。
func ValidateCatalog(defs []ComponentDefinition) error {
	byName := make(map[ComponentName]ComponentDefinition, len(defs))
	for _, d := range defs {
		if d.Name == "" {
			return fmt.Errorf("component with empty name")
		}
		if _, dup := byName[d.Name]; dup {
			return fmt.Errorf("component %q is defined twice", d.Name)
		}
		byName[d.Name] = d
	}
	for _, d := range defs {
		for _, dep := range d.DependsOn {
			if _, ok := byName[dep]; !ok {
				return fmt.Errorf("component %q depends on undefined component %q", d.Name, dep)
			}
		}
		for _, c := range d.Connections {
			if _, ok := byName[c.To]; !ok {
				return fmt.Errorf("component %q connects to undefined component %q", d.Name, c.To)
			}
		}
		if err := validateBuildTargets(d.BuildTargets); err != nil {
			return fmt.Errorf("component %q: build targets: %w", d.Name, err)
		}
		if err := ValidateCandidates(d.ExtraArgs); err != nil {
			return fmt.Errorf("component %q: extra args: %w", d.Name, err)
		}
		for _, extra := range d.ExtraArgs {
			if len(extra.Value.Args) == 0 || extra.Value.Reason == "" {
				return fmt.Errorf("component %q: extra args %q need arguments and a reason: %w", d.Name, extra.ID, ErrInvalidArgument)
			}
			if err := (ArgChanges{Add: extra.Value.Args}).Validate(); err != nil {
				return fmt.Errorf("component %q: extra args %q: %w", d.Name, extra.ID, err)
			}
		}
		if err := validateLaunchEnv(d.Env); err != nil {
			return fmt.Errorf("component %q: env: %w", d.Name, err)
		}
		if d.ReadyURL == "" && len(d.ReadyFallbackURLs) > 0 {
			return fmt.Errorf("component %q has ready fallback URLs without a ready URL", d.Name)
		}
		if le := d.LeaderElection; le != nil {
			if err := le.Lease.Validate(); err != nil {
				return fmt.Errorf("component %q: %w", d.Name, err)
			}
			// 空の文は、どのログの行にも含まれる。
			if slices.Contains(le.LostLogs(), "") {
				return fmt.Errorf("component %q: leader election needs the log line printed when leadership is lost, and no empty ones", d.Name)
			}
			if len(le.LostExitCodes) == 0 {
				return fmt.Errorf("component %q: leader election needs the exit codes used when leadership is lost", d.Name)
			}
			for name, value := range le.LongPauseFlags {
				if name == "" || strings.HasPrefix(name, "-") || value == "" {
					return fmt.Errorf("component %q: long pause flag %q=%q needs a name without dashes and a value: %w", d.Name, name, value, ErrInvalidArgument)
				}
			}
		}
	}
	const (
		unvisited = iota
		visiting
		done
	)
	state := make(map[ComponentName]int, len(defs))
	var visit func(ComponentName) error
	visit = func(n ComponentName) error {
		switch state[n] {
		case visiting:
			return fmt.Errorf("dependency cycle through component %q", n)
		case done:
			return nil
		}
		state[n] = visiting
		for _, dep := range byName[n].DependsOn {
			if err := visit(dep); err != nil {
				return err
			}
		}
		state[n] = done
		return nil
	}
	for _, d := range defs {
		if err := visit(d.Name); err != nil {
			return err
		}
	}
	return nil
}

// StartOrder は、定義の集まりを起動する順に並べた名前を返す。DependsOn の先を、依存する側より前に置く。
// それ以外は定義の順を保つ。止めるときは逆の順にする。定義が ValidateCatalog を通らなければ error を返す。
func StartOrder(defs []ComponentDefinition) ([]ComponentName, error) {
	if err := ValidateCatalog(defs); err != nil {
		return nil, err
	}
	byName := make(map[ComponentName]ComponentDefinition, len(defs))
	for _, d := range defs {
		byName[d.Name] = d
	}
	placed := make(map[ComponentName]bool, len(defs))
	out := make([]ComponentName, 0, len(defs))
	var place func(ComponentName)
	place = func(n ComponentName) {
		if placed[n] {
			return
		}
		placed[n] = true
		for _, dep := range byName[n].DependsOn {
			place(dep)
		}
		out = append(out, n)
	}
	for _, d := range defs {
		place(d.Name)
	}
	return out, nil
}

// BuildSource はビルドに使うソースコード。
type BuildSource struct {
	// Resolved はビルドする参照先。
	Resolved ResolvedSource
	// Dir は、ビルドを行うディレクトリ（ビルドを行うマシンの中の絶対パス）。Resolved のファイルを
	// SourceFetcher.Fetch で取り出したディレクトリか、作業ツリーを使うときは Resolved.WorkTree。
	Dir string
	// GoVersion は、ビルドに使う Go のバージョン（GoVersionRules で Dir から決めたもの）。参照先ごとに違う。
	GoVersion string
	// Edit は、ソースに重ねる書き換えのバージョン。書き換えがなければ空。Overlay は、そのバージョンを書き出したファイルを元のファイルに
	// 重ねる go build -overlay の JSON（GoOverlayJSON）の、ビルドを行うマシンの中の絶対パス。Edit が空なら空
	// （docs/decisions/0029-source-edit-versions.md）。Overlay のパスには Edit を含める（バージョンが変われば計画の Command も
	// 変わり、Edit を渡さない先でも別のビルドと分かるように）。
	Edit    EditVersionID
	Overlay string
}

// OverlayFlag は、Overlay を go のコマンドに渡すフラグ（-overlay=<Overlay>）を返す。Overlay が空なら空を返す。
// Overlay が絶対パスでないとき、空白を含むとき（GOFLAGS は空白で区切る）は ErrInvalidPath を、Edit と Overlay の
// 片方だけが空のときは ErrInvalidArgument を返す。
func (s BuildSource) OverlayFlag() (string, error) {
	if (s.Edit == "") != (s.Overlay == "") {
		return "", fmt.Errorf("%w: edit %q and overlay %q must be both set or both empty", ErrInvalidArgument, s.Edit, s.Overlay)
	}
	if s.Overlay == "" {
		return "", nil
	}
	if !path.IsAbs(s.Overlay) || strings.ContainsFunc(s.Overlay, unicode.IsSpace) {
		return "", fmt.Errorf("%w: overlay %q is not an absolute path without spaces", ErrInvalidPath, s.Overlay)
	}
	return "-overlay=" + s.Overlay, nil
}

// BuildPlan は、コンポーネントを1つビルドする計画。ビルドの方法（port.Builder）が作り、
// BuildRunner が Command を実行し、ProcessSupervisor が Binary を起動に使う。
type BuildPlan struct {
	// Source はビルドに使うソースコード、Target はビルドの対象（ComponentDefinition.BuildTarget）。
	Source BuildSource
	Target string
	// Command はビルドのコマンド。Command.Dir は Source.Dir にする。Stdin、Stdout、Stderr は空にし、
	// 実行する側がログにつなぐ。
	Command Command
	// Binary は、ビルドでできるバイナリの絶対パス。Source.Dir の中にする。
	Binary string
}

// BuildID は、ビルドの計画の中身から作る ID。同じ ID の計画は、同じビルドの結果になる。
type BuildID string

// ID は、p の中身から作る ID を返す。コミット、ディレクトリ、Go のバージョン、書き換えのバージョン、対象、コマンド、バイナリの
// どれかが違えば、違う ID になる。作業ツリーは中身が変わりうるので空を返す。コミットが分からないときも空。
func (p BuildPlan) ID() BuildID {
	if p.Source.Resolved.WorkTree != "" || p.Source.Resolved.Commit == "" {
		return ""
	}
	h := sha256.New()
	// 長さを付けて書き、項目の境目がずれた計画を同じ ID にしない。
	write := func(items ...string) {
		fmt.Fprintf(h, "%d:", len(items))
		for _, v := range items {
			fmt.Fprintf(h, "%d:%s", len(v), v)
		}
	}
	write(p.Source.Resolved.Commit, p.Source.Dir, p.Source.GoVersion, string(p.Source.Edit), p.Target, p.Command.Dir, p.Binary)
	write(p.Command.Args...)
	write(p.Command.Env...)
	return BuildID(hex.EncodeToString(h.Sum(nil)))
}

// SameBuild は、p と q が同じビルドの結果になる計画かを返す（ID）。ID のない計画（作業ツリー）は、常に false。
func (p BuildPlan) SameBuild(q BuildPlan) bool {
	return p.ID() != "" && p.ID() == q.ID()
}

// Process は起動したコンポーネントのプロセス。追跡の方式はこれを手がかりにアタッチする。
type Process struct {
	Component ComponentName
	// PID は、そのコンポーネントを置いた Box の中の PID（Box のエージェントから見た PID）。バックエンドのプロセスから
	// 見た PID ではない（docs/decisions/0006-runtime-topology.md）。追跡のアタッチは Box のエージェントが行う。
	PID int
	// BinaryPath は、起動したバイナリの、Box の中の絶対パス。ビルドの計画の Binary ではなく、ビルドが成功したときに
	// port.BuildRunner の実装が起動用に複製したもの（中身は計画の Binary と同じ）。実装は、このファイルの中身を
	// 書き換えない（新しいビルドは別のパスに置く）。追跡やスナップショットは、このファイルを起動したときの
	// バイナリとして読み、ハードリンクで残す。
	BinaryPath string
}

// ComponentState はコンポーネントのプロセスの状態。全体図には DisplayState で、最後のビルドの状態と
// 合わせたものを表示する。
type ComponentState string

const (
	StateStopped      ComponentState = "stopped"
	StateBuilding     ComponentState = "building"
	StateInitializing ComponentState = "initializing"
	StateRunning      ComponentState = "running"
	StateShuttingDown ComponentState = "shutting-down"
	StateFailed       ComponentState = "failed"
)

// BuildPhase は、コンポーネントの最後のビルドの段階。
type BuildPhase string

const (
	BuildNone      BuildPhase = "none"
	BuildRunning   BuildPhase = "building"
	BuildSucceeded BuildPhase = "succeeded"
	BuildFailed    BuildPhase = "failed"
)

// BuildStatus は、コンポーネントの最後のビルドの状態。プロセスの状態（ComponentState）とは別に持つ。
// 動いているコンポーネントをビルドし直すあいだ、プロセスは running のままで、ビルドの状態だけが変わる。
type BuildStatus struct {
	Phase BuildPhase
	// Time は、ビルド中なら始めた時刻、終わっていれば終えた時刻。BuildNone では空。
	Time time.Time
	// Reason は、失敗したときの原因の要約。詳しい原因はビルドのログで示す。
	Reason string
	// StartedAfter は、このビルドが終わったあとに、コンポーネントを起動した（Start か Restart）かどうか。
	StartedAfter bool
}

// DisplayState は、全体図に出す状態を返す（要件の「クラスタの状態の俯瞰の受入条件」）。次の順に決める。
//
//  1. ビルド中なら StateBuilding。
//  2. プロセスが止まりつつあれば StateShuttingDown。ビルドの失敗より先に返す。要件は、全体図で
//     シャットダウン中に変わる様子を表示することを求めており、ビルドの失敗のあとに前のビルドで起動し直すときも
//     （Restart、Cluster の Stop）、プロセスを止めていることを示すためである。止めている短いあいだだけなので、
//     失敗の表示は次の StateStopped で戻る。
//  3. 最後のビルドが失敗し、そのあとまだ起動し直していなければ（StartedAfter が false）StateFailed。
//     止まったコンポーネント（StateStopped）でも、最後のビルドが失敗していれば StateFailed になる。
//  4. それ以外はプロセスの状態をそのまま返す。
func DisplayState(state ComponentState, build BuildStatus) ComponentState {
	switch {
	case build.Phase == BuildRunning:
		return StateBuilding
	case state == StateShuttingDown:
		return StateShuttingDown
	case build.Phase == BuildFailed && !build.StartedAfter:
		return StateFailed
	default:
		return state
	}
}

// StateChange は状態の変化の通知。プロセスの状態か、最後のビルドの状態のどちらかが変わったときに流す。
type StateChange struct {
	Component ComponentName
	// State は、変化した時点のプロセスの状態。ビルドの状態だけが変わったときは、前と同じ値になる。
	State ComponentState
	// Build は、変化した時点の最後のビルドの状態。
	Build BuildStatus
	Time  time.Time
	// Reason は失敗したときの理由の要約。詳しい原因はログで示す。
	Reason string
	// Exit は、プロセスが Stop を経ずに自分で終わったときの終わり方。State が StateFailed の変化にだけ載せ、
	// ほかの変化では nil にする。終わった理由（たとえばリーダーを失って終わったか）を、ログとあわせて見分けるのに使う
	// （docs/experiments/0005-breakpoint-lease.md の「実機で試したあとに選んだ案」）。
	Exit *ProcessExit
}

// ProcessExit は、プロセスが終わったときの終わり方。
type ProcessExit struct {
	// Code は終了コード。シグナルで終わったときは -1（os.ProcessState.ExitCode と同じ）。
	Code int
}

// Settings はコンポーネントの設定値と feature gate。
type Settings struct {
	Flags        map[string]string
	FeatureGates map[string]bool
}

// LogKind はログの種類。
type LogKind string

const (
	LogBuild LogKind = "build"
	LogRun   LogKind = "run"
)

// LogLine はログの1行。
type LogLine struct {
	Component ComponentName
	Kind      LogKind
	Time      time.Time
	Text      string
}
