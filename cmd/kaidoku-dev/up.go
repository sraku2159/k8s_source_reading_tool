package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc"
	agentx509 "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agentcredentialissuer/x509"
	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/container"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/container/images"
	kubex509 "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kubernetescredentialsource/x509"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/recordscopy"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// up と down は、Mac の側で、フェーズ1の構成のコンテナを用意するコマンドと、消すコマンド
// （docs/decisions/0006-runtime-topology.md の「決めたこと」の3、0013、0014、0015）。
const (
	upCommand   = "up"
	downCommand = "down"
)

// imageDefinitions は、外から置き換えることのできるイメージの定義（役割は3つ、0015 の「決めたこと」の1）。
var imageDefinitions = registerDefinitions(images.Kind())

// imageTag は、役割 role のイメージを作るときに付ける名前。作るたびに同じ名前に付け直す。
func imageTag(role string) string { return "kaidoku-dev-" + role + ":local" }

// phase1ImageNames は、組み込みの定義で起動のコマンドが作るイメージの名前。
func phase1ImageNames() phase1Images {
	return phase1Images{Component: imageTag(images.Component), Build: imageTag(images.Build), Backend: imageTag(images.Backend)}
}

// upOptions は、up と down の設定。
type upOptions struct {
	// docker は docker 互換の CLI。
	docker string
	// context は、Dockerfile のあるディレクトリ（kaidoku-dev のリポジトリ）。up だけが使う。
	context string
	// definitions は、外の定義のディレクトリ（絶対パス。シンボリックリンクはたどったもの）。空なら渡さない。up だけが使う。
	definitions string
	// state は、Mac に残すもの（Kubernetes の認証局と鍵（0014）と、エージェントの通信の認証局と証明書と鍵（0010））を
	// 置くディレクトリ（絶対パス）。
	state string
	// records は、ゴール、トレース、ソースの書き換えを置く Mac のディレクトリ（絶対パス、records.go）。空なら、前の up と同じ所。
	// up だけが使う。
	records string
	// recordsInVolume は、記録をコンテナのボリュームに置くか。前の up の records を使うのをやめる。up だけが使う。
	recordsInVolume bool
	// data は、down でボリューム（ソース、ビルドの出力、コンテナごとのデータ）も消すか。down だけが使う。
	data bool
}

func parseUpOptions(command string, args []string, stderr io.Writer) (upOptions, error) {
	opts := upOptions{}
	fs := flag.NewFlagSet("kaidoku-dev "+command, flag.ContinueOnError)
	fs.SetOutput(stderr)
	if command != kubeconfigCommand {
		fs.StringVar(&opts.docker, "docker", "docker", "docker 互換の CLI（OrbStack の docker など）")
	}
	if command == upCommand {
		fs.StringVar(&opts.context, "context", ".", "Dockerfile のあるディレクトリ（kaidoku-dev のリポジトリ）")
		definitionsFlag(fs, &opts.definitions)
		fs.StringVar(&opts.records, "records", "", "ゴール、トレース、ソースの書き換えを置く Mac のディレクトリ。初めて指定したときは、いまある記録をコピーする（元は消さない）。次の up からは、付けなくても同じディレクトリを使う。down -data でも消さない")
		fs.BoolVar(&opts.recordsInVolume, "records-in-volume", false, "-records で指定したディレクトリを使うのをやめ、コンテナのボリュームに残っている、指定する前の記録に戻す")
	}
	if command == downCommand {
		fs.BoolVar(&opts.data, "data", false, "ボリューム（ソース、ビルドの出力、etcd のデータ、スナップショット、ゴール、トレースなど）も消す。up -records で指定した Mac のディレクトリは消さない")
	}
	fs.StringVar(&opts.state, "state", "", "Kubernetes とエージェントの通信の認証局と鍵を残すディレクトリ（デフォルトはユーザーの設定のディレクトリの下の kaidoku-dev）")
	if err := fs.Parse(args); err != nil {
		return upOptions{}, err
	}
	if fs.NArg() > 0 {
		return upOptions{}, fmt.Errorf("%s: unexpected arguments %q", command, fs.Args())
	}
	if opts.docker == "" && command != kubeconfigCommand {
		return upOptions{}, fmt.Errorf("%s: -docker must not be empty", command)
	}
	if opts.state == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return upOptions{}, fmt.Errorf("%s: no -state and no user config directory: %w", command, err)
		}
		opts.state = filepath.Join(dir, "kaidoku-dev")
	}
	state, err := filepath.Abs(opts.state)
	if err != nil {
		return upOptions{}, err
	}
	opts.state = state
	if opts.records != "" {
		if opts.recordsInVolume {
			return upOptions{}, fmt.Errorf("%s: choose either -records or -records-in-volume", command)
		}
		if opts.records, err = filepath.Abs(opts.records); err != nil {
			return upOptions{}, err
		}
	}
	if command == upCommand {
		if _, err := os.Stat(filepath.Join(opts.context, "Dockerfile")); err != nil {
			return upOptions{}, fmt.Errorf("%s: -context %q has no Dockerfile (run in the kaidoku-dev repository or pass -context): %w", command, opts.context, err)
		}
		if opts.definitions, err = definitionsSource(opts.definitions); err != nil {
			return upOptions{}, fmt.Errorf("%s: -definitions: %w", command, err)
		}
	}
	return opts, nil
}

// definitionsSource は、外の定義のディレクトリの指定 dir を、コンテナに見せるディレクトリの絶対パスに直す。空なら空を返す。
func definitionsSource(dir string) (string, error) {
	if dir == "" {
		return "", nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return "", err
	}
	if info, err := os.Stat(abs); err != nil {
		return "", err
	} else if !info.IsDir() {
		return "", fmt.Errorf("%q is not a directory: %w", dir, domain.ErrInvalidArgument)
	}
	return abs, nil
}

// imageBuilder は、定義 d のとおりに Dockerfile のステージを作り、tag を付ける。作り済みのイメージの定義なら、手元に用意する。
type imageBuilder func(ctx context.Context, d images.Definition, tag string) error

// dockerBuilder は、docker build でステージを作り、作り済みのイメージは docker pull で取る imageBuilder を返す。キャッシュが効くので、変わっていなければすぐ終わる。
func dockerBuilder(docker, contextDir string, stdout, stderr io.Writer) imageBuilder {
	run := func(ctx context.Context, stdout, stderr io.Writer, args ...string) error {
		cmd := exec.CommandContext(ctx, docker, args...)
		cmd.Stdout, cmd.Stderr = stdout, stderr
		return cmd.Run()
	}
	return func(ctx context.Context, d images.Definition, tag string) error {
		if d.Image != "" {
			if run(ctx, io.Discard, io.Discard, "image", "inspect", "--", d.Image) == nil {
				return nil
			}
			if err := run(ctx, stdout, stderr, "pull", "--", d.Image); err != nil {
				return fmt.Errorf("docker pull %s: %w", d.Image, err)
			}
			return nil
		}
		if err := run(ctx, stdout, stderr, dockerBuildArgs(contextDir, d, tag)...); err != nil {
			return fmt.Errorf("docker build --target %s: %w", d.Target, err)
		}
		return nil
	}
}

// dockerBuildArgs は、定義 d のステージを contextDir から作る docker の引数を返す。
func dockerBuildArgs(contextDir string, d images.Definition, tag string) []string {
	args := []string{"build", "--file", filepath.Join(contextDir, d.Dockerfile), "--target", d.Target, "--tag", tag}
	for _, k := range slices.Sorted(maps.Keys(d.Args)) {
		args = append(args, "--build-arg", k+"="+d.Args[k])
	}
	return append(args, "--", contextDir)
}

// buildPhase1Images は、フェーズ1のイメージを、組み込みの定義に外の定義 external を重ねたとおりに用意し、その名前を
// 返す。作り済みのイメージも、コンテナに触る前に手元にそろえる（取れない名前で、動いているコンテナを消さない）。
func buildPhase1Images(ctx context.Context, build imageBuilder, external definitions.Set) (phase1Images, error) {
	overlay, err := imageDefinitions.Overlay(external)
	if err != nil {
		return phase1Images{}, err
	}
	names := map[string]string{}
	for _, d := range overlay.Items {
		names[d.Role] = cmp.Or(d.Image, imageTag(d.Role))
		if err := build(ctx, d, names[d.Role]); err != nil {
			return phase1Images{}, err
		}
	}
	return phase1Images{Component: names[images.Component], Build: names[images.Build], Backend: names[images.Backend]}, nil
}

// phase1 は、コントロールプレーンの4つと kube-proxy を置くフェーズ1の構成と、そのコンポーネントの定義（デフォルトの定義に
// 外の定義 external を重ねたもの）を返す。
func phase1(images phase1Images, external definitions.Set) (domain.RuntimeDefinition, port.ComponentCatalog, error) {
	overlay, err := componentDefinitions.Overlay(external)
	if err != nil {
		return domain.RuntimeDefinition{}, nil, err
	}
	defs := overlay.Items
	catalog, err := componentbuiltin.New(defs...)
	if err != nil {
		return domain.RuntimeDefinition{}, nil, err
	}
	names := make([]domain.ComponentName, len(defs))
	for i, d := range defs {
		names[i] = d.Name
	}
	def, err := phase1Definition(names, images)
	if err != nil {
		return domain.RuntimeDefinition{}, nil, err
	}
	return def, catalog, nil
}

// containerEnvironment は、フェーズ1のコンテナを作るコンテナの提供者を返す。external が空でなければ、その外の定義のディレクトリを、
// どのコンテナにも読み取り専用で見せ、コンテナのコマンドに渡す。records が空でなければ、その Mac のディレクトリを、バックエンドの
// コンテナにだけ、書けるように見せる。
func containerEnvironment(docker, external, records string) (*container.Environment, error) {
	cfg := container.Config{Docker: docker, Command: boxCommand, WriteCredentials: agentrpc.WriteCredentials}
	if external != "" {
		cfg.HostDirs = append(cfg.HostDirs, container.HostDir{Source: external, Path: definitionsDir})
		cfg.Command = boxCommandWithDefinitions
	}
	if records != "" {
		cfg.HostDirs = append(cfg.HostDirs, container.HostDir{Source: records, Path: recordsMount, Box: backendBox, Writable: true})
		cfg.Command = commandWithRecords(cfg.Command)
	}
	return container.New(cfg)
}

// commandWithRecords は、command に、バックエンドのコンテナだけ、recordsMount の中を記録の保存先として渡したもの。
func commandWithRecords(command func(domain.BoxSet, domain.Box) []string) func(domain.BoxSet, domain.Box) []string {
	return func(set domain.BoxSet, box domain.Box) []string {
		args := command(set, box)
		if box.Name == backendBox {
			args = append(args, "-records", path.Join(recordsMount, recordscopy.Dir))
		}
		return args
	}
}

// boxCommandWithDefinitions は、boxCommand に、definitionsDir を外の定義のディレクトリとして渡したもの。
func boxCommandWithDefinitions(set domain.BoxSet, box domain.Box) []string {
	return append(boxCommand(set, box), "-definitions", definitionsDir)
}

// newProvisioner は、env でコンテナを作る Provisioner を返す。手順の進み具合は out に1行ずつ書く。
func newProvisioner(state string, env port.Environment, catalog port.ComponentCatalog, out io.Writer) (*usecase.Provisioner, error) {
	kube, err := kubex509.New(kubex509.Config{Dir: filepath.Join(state, "kubernetes"), Catalog: catalog})
	if err != nil {
		return nil, err
	}
	return usecase.NewProvisioner(usecase.ProvisionerConfig{
		Environments: map[string]port.Environment{container.Name: env},
		Credentials:  agentx509.New(agentx509.Config{Dir: filepath.Join(state, "agent")}),
		Kubernetes:   kube,
		Report:       func(e usecase.ProgressEvent) { fmt.Fprintln(out, progressLine(e)) },
	})
}

// progressLine は、手順の進み具合の1行。
func progressLine(e usecase.ProgressEvent) string {
	line := fmt.Sprintf("%s %s: %s", e.Step, e.Target, e.Status)
	if e.Error != "" {
		line += ": " + e.Error
	}
	return line
}

// up は、イメージを作り、フェーズ1のコンテナを用意して、UI のアドレスを out に書く。prepare は、イメージを作ったあと、コンテナに触る前に
// 呼ぶ（記録のコピー）。nil なら何もしない。
func up(ctx context.Context, opts upOptions, build imageBuilder, env port.Environment, prepare func(context.Context, domain.RuntimeDefinition) error, out io.Writer) error {
	external := definitions.Read(opts.definitions)
	if err := printDefinitions(out, external); err != nil {
		return err
	}
	names, err := buildPhase1Images(ctx, build, external)
	if err != nil {
		return err
	}
	def, catalog, err := phase1(names, external)
	if err != nil {
		return err
	}
	p, err := newProvisioner(opts.state, env, catalog, out)
	if err != nil {
		return err
	}
	if prepare != nil {
		if err := prepare(ctx, def); err != nil {
			return err
		}
	}
	ep, err := p.Provision(ctx, def)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "UI: http://%s/\n", ep.UI)
	return nil
}

// down は、フェーズ1のコンテナと内側のネットワークを消す。opts.data ならボリューム（共有ボリュームとコンテナごとのデータボリューム、
// 保存したデータを含む）も消し、そうでなければ残す（次の up がそのまま使う）。イメージと、Mac に残した Kubernetes と
// エージェントの通信の認証局は消さない。
func down(ctx context.Context, opts upOptions, env port.Environment, out io.Writer) error {
	def, catalog, err := phase1(phase1ImageNames(), definitions.Set{})
	if err != nil {
		return err
	}
	p, err := newProvisioner(opts.state, env, catalog, out)
	if err != nil {
		return err
	}
	scope := domain.DestroyBoxes
	if opts.data {
		scope = domain.DestroyWithData
	}
	return p.Destroy(ctx, def, scope)
}

func runUpDown(ctx context.Context, command string, args []string, stdout, stderr io.Writer) error {
	opts, err := parseUpOptions(command, args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if command == downCommand {
		return runDown(ctx, opts, stdout)
	}
	records, err := chooseRecords(opts)
	if err != nil {
		return err
	}
	env, err := containerEnvironment(opts.docker, opts.definitions, records.dir)
	if err != nil {
		return err
	}
	prepare := func(ctx context.Context, def domain.RuntimeDefinition) error {
		if err := prepareRecords(ctx, records, env, def, stdout); err != nil {
			return err
		}
		return chosenRecords(opts.state).Save(records.dir)
	}
	return up(ctx, opts, dockerBuilder(opts.docker, opts.context, stderr, stderr), env, prepare, stdout)
}

func runDown(ctx context.Context, opts upOptions, out io.Writer) error {
	env, err := containerEnvironment(opts.docker, "", "")
	if err != nil {
		return err
	}
	if err := down(ctx, opts, env, out); err != nil {
		return err
	}
	dir, err := chosenRecords(opts.state).Load()
	if err != nil {
		return err
	}
	if dir != "" {
		fmt.Fprintf(out, "%s の記録（ゴール、トレース、ソースの書き換え）は消していません。次の up でも使います\n", filepath.Join(dir, recordscopy.Dir))
	}
	return nil
}
