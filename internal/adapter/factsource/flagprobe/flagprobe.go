// Package flagprobe は、port.FactSource の、コンポーネントが起動オプションを受け取るかを調べる実装。
//
// --help に出る起動オプションは「あった」とする。出ないものは、非推奨で隠れているだけかもしれないので、
// `<バイナリ> --名前= --help` を実行して、知らない起動オプションだと答えたときだけ「なかった」とする。引数は前から順に
// 読まれるので、知っていれば --help の説明か、値が正しくないという誤りになる。どちらでもコンポーネントは動き出さない。
//
// 知らない起動オプションへの答えは、Kubernetes のコンポーネント（pflag）では v1.0 から v1.36 まで "unknown flag: --名前"
// （https://github.com/kubernetes/kubernetes/blob/v1.0.0/Godeps/_workspace/src/github.com/spf13/pflag/flag.go?plain=1#L528、
// https://github.com/kubernetes/kubernetes/blob/v1.36.0/vendor/github.com/spf13/pflag/flag.go?plain=1#L1006）、etcd
// （標準ライブラリの flag）では "flag provided but not defined: -名前"。
package flagprobe

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "flagprobe"

const (
	// timeout は、1つの起動オプションの答えを待つ時間。
	timeout = 30 * time.Second
	// parallel は、同時に実行するプロセスの数。
	parallel = 4
	// maxOutput は、1回の実行で読む出力の上限（v1.36.0 の kube-apiserver の --help で約 66KB）。
	maxOutput = 1 << 20
)

// Locate は、target をビルドしたバイナリの絶対パスを返す。まだビルドしていなくても、できる場所を返してよい。
type Locate func(ctx context.Context, target domain.FactTarget) (string, error)

// Environ は、target のバイナリを実行するときに足す環境変数（NAME=value）を返す。コンポーネントの定義の環境変数
// （domain.FitEnv）を渡すのに使う。
type Environ func(ctx context.Context, target domain.FactTarget) ([]string, error)

// Source は port.FactSource の実装。
type Source struct {
	flags   port.FlagDocSource
	locate  Locate
	environ Environ
}

var _ port.FactSource = Source{}

// New は、flags の一覧にない起動オプションを、locate の返すバイナリを、environ の環境変数を足して実行して調べる Source を
// 返す。environ が nil なら何も足さない。
func New(flags port.FlagDocSource, locate Locate, environ Environ) (Source, error) {
	if flags == nil || locate == nil {
		return Source{}, fmt.Errorf("flag probe: missing the flag source or locate: %w", domain.ErrInvalidArgument)
	}
	return Source{flags: flags, locate: locate, environ: environ}, nil
}

// Kinds は port.FactSource を満たす。
func (s Source) Kinds() []domain.FactKind { return []domain.FactKind{domain.FactFlagAccepted} }

// Facts は port.FactSource を満たす。
func (s Source) Facts(ctx context.Context, target domain.FactTarget, keys []domain.FactKey) (domain.Facts, error) {
	if err := ctx.Err(); err != nil {
		return domain.Facts{}, err
	}
	if len(keys) == 0 {
		return domain.Facts{}, nil
	}
	path, err := s.locate(ctx, target)
	if err != nil {
		return domain.Facts{}, fmt.Errorf("flag probe: locate %s: %w", target.Component, err)
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return domain.Facts{}, &domain.UnknownError{
			Cause: domain.UnknownNotBuilt,
			Err:   fmt.Errorf("flag probe: %s is not built yet (%s): %w", target.Component, path, domain.ErrNotReady),
		}
	} else if err != nil {
		return domain.Facts{}, fmt.Errorf("flag probe: %w", err)
	}

	listed := s.listed(ctx, target)
	var out domain.Facts
	var hidden []probe
	for _, k := range keys {
		_, subject := k.Split()
		name, ok := domain.FlagName(subject)
		switch {
		case !ok || strings.Contains(subject, "="):
			out.SetUnknown(k, fmt.Sprintf("%q is not a flag like --name", subject))
		case listed[name]:
			out.Set(k, "")
		default:
			hidden = append(hidden, probe{key: k, name: name})
		}
	}
	if len(hidden) == 0 {
		return out, nil
	}
	var env []string
	if s.environ != nil {
		if env, err = s.environ(ctx, target); err != nil {
			return domain.Facts{}, fmt.Errorf("flag probe: environment of %s: %w", target.Component, err)
		}
	}
	return ask(ctx, path, env, hidden, out)
}

// listed は、--help に出る起動オプションの名前を返す。--help を読めなければ空を返し、1つずつ実行して調べる。
func (s Source) listed(ctx context.Context, target domain.FactTarget) map[string]bool {
	docs, err := s.flags.Flags(ctx, target.Component, target.Source)
	if err != nil {
		return nil
	}
	names := make(map[string]bool, len(docs))
	for _, d := range docs {
		names[d.Name] = true
	}
	return names
}

// probe は、実行して調べる起動オプション1つ。
type probe struct {
	key  domain.FactKey
	name string
}

// ask は、probes を、env を足して path を実行して調べ、答えを out に足して返す。
func ask(ctx context.Context, path string, env []string, probes []probe, out domain.Facts) (domain.Facts, error) {
	answers := make([]answer, len(probes))
	slots := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for i, p := range probes {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			answers[i] = run(ctx, path, env, p.name)
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return domain.Facts{}, err
	}
	for i, p := range probes {
		switch a := answers[i]; {
		case a.unknown != nil:
			out.SetUnknownError(p.key, a.unknown)
		case a.accepted:
			out.Set(p.key, "")
		default:
			out.SetAbsent(p.key)
		}
	}
	return out, nil
}

// answer は、起動オプション1つについての答え。unknown が nil でなければ、分からなかった理由。
type answer struct {
	accepted bool
	unknown  error
}

// unknownAnswer は、原因の種類 cause と理由の文から、分からなかったことの答えを返す。
func unknownAnswer(cause domain.UnknownCause, format string, args ...any) answer {
	return answer{unknown: &domain.UnknownError{Cause: cause, Err: fmt.Errorf(format, args...)}}
}

// run は、env を足して path --name= --help を実行し、出力から答えを読む。作業ディレクトリは一時ディレクトリにする。
func run(ctx context.Context, path string, env []string, name string) answer {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out := &headBuffer{max: maxOutput}
	cmd := exec.CommandContext(ctx, path, "--"+name+"=", "--help")
	cmd.Dir = os.TempDir()
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil // 終了コード 0 で終わったが、子プロセスが出力を開いたままにした。読めた分から答えを読む。
	}
	if ctx.Err() != nil {
		return unknownAnswer(domain.UnknownTimedOut, "--%s= --help did not finish: %w", name, ctx.Err())
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return unknownAnswer(domain.UnknownNotRun, "--%s= --help: %w", name, err)
	}
	return classify(name, out.String(), err == nil)
}

// known は、起動オプションを知っているときの、終了コードが 0 でない答え。値が正しくない（pflag の "invalid argument"、
// 標準ライブラリの flag の "invalid value"）か、--help まで読み進んだ（古い pflag は終了コード 2 で終わる）。
var known = regexp.MustCompile(`invalid argument|invalid value|help requested|(?m)^Usage`)

// classify は、出力 out から、起動オプション name を受け取るかを読む。ok は、終了コードが 0 だったか。
func classify(name, out string, ok bool) answer {
	notDefined := regexp.MustCompile(`(unknown flag: -|flag provided but not defined: )-` + regexp.QuoteMeta(name) + `(\s|$)`)
	switch {
	case notDefined.MatchString(out):
		return answer{}
	case ok || known.MatchString(out):
		return answer{accepted: true}
	}
	first, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	return unknownAnswer(domain.UnknownUnreadableAnswer, "--%s= --help ended with an answer that cannot be read: %q", name, first)
}

// headBuffer は、先頭の max バイトだけを残す。超えた分は捨てる（書く側は止めない）。
type headBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *headBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if room := b.max - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

func (b *headBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
