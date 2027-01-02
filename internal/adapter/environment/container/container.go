// Package container は port.Environment（実行環境の提供者）の、コンテナのランタイムの実装。docker 互換の CLI を直接呼び、
// 組のコンテナをコンテナに、共有ボリュームを volume に、内側のネットワークを bridge のネットワークにする
// （docs/decisions/0006-runtime-topology.md の「決めたこと」の4と5）。docker compose には頼らない。
//
// 使う docker のコマンド（Docker 29 の `docker <コマンド> --help` と https://docs.docker.com/reference/cli/docker/ で確かめた）:
//   - `docker container inspect --format FORMAT NAME`: 1つのコンテナの状態とラベル。ないときは "No such container"。
//   - `docker container create [OPTIONS] IMAGE [COMMAND] [ARG...]`、`docker container start`、`docker container restart`
//   - `docker container cp SRC/. NAME:/`: SRC の中身を / から下に入れる（途中のディレクトリも作る）。所有者は root になる。
//   - `docker container rm --force NAME`、`docker volume create|rm`、`docker network inspect|create|rm`
//   - `docker image inspect --format FORMAT IMAGE`: イメージの ID。コンテナの `.Image`（作ったときのイメージの ID）と比べる。
//
// 権限（domain.Permission）の読み替えは実験 0011（docs/experiments/0011-container-tracing.md）に従う。eBPF は
// CAP_BPF、CAP_PERFMON と、書き込めるホストの tracefs（Linux 6.16 以降は CAP_SYS_ADMIN なしで付けるのに要る）。
// ptrace は、Yama のあるカーネルのために CAP_SYS_PTRACE を足す。docker.sock はどのコンテナにも渡さない。
package container

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録の名前。
const Name = "container"

// CredentialsDir は、コンテナの中で、エージェントの証明書と鍵を置くディレクトリ。エージェントには
// `-credentials CredentialsDir` で渡す。イメージと共有ボリュームには置かない。
const CredentialsDir = "/run/kaidoku/credentials"

// tracefs は、eBPF の権限のコンテナに渡すホストの tracefs。
const tracefs = "/sys/kernel/tracing"

// ラベル。作ったものを構成とコンテナで見分け、定義が変わったかを比べる。
const (
	labelSet        = "io.kaidoku.set"
	labelBox        = "io.kaidoku.box"
	labelDefinition = "io.kaidoku.definition"
	// labelCredentials は、作ったときに置いた証明書と鍵のハッシュ。変わったら作り直す（コンテナのラベルはあとから
	// 変えられないので、置き換えて起動し直すのではなく、作り直してラベルも新しくする）。
	labelCredentials = "io.kaidoku.credentials"
)

// Runner は docker のコマンドを1つ実行し、標準出力を返す。失敗したら、標準エラーの中身を含むエラーを返す。
type Runner func(ctx context.Context, args ...string) ([]byte, error)

// Config は Environment の設定。
type Config struct {
	// Docker は docker 互換の CLI のパス。空なら PATH の docker。Run があれば使わない。
	Docker string
	// Run は、docker のコマンドの実行の代わり（テスト用）。nil なら Docker を exec で呼ぶ。
	Run Runner
	// Command は、コンテナで動かすコマンド（イメージの後ろに付ける引数、PID 1 になるエージェントの起動）を返す。
	// 必須。同じ定義の組には同じ値を返すこと（定義が変わったかの比べに含める）。
	Command func(set domain.BoxSet, box domain.Box) []string
	// HostDirs は、コンテナに見せる、docker を動かす側のディレクトリ。
	HostDirs []HostDir
	// WriteCredentials は、dir に、エージェントが読む形で証明書と鍵を書く。必須。
	WriteCredentials func(dir string, creds domain.AgentCredentials) error
}

// HostDir は、docker を動かす側のディレクトリ Source を、コンテナの中の Path に見せること。どちらも絶対パス。
type HostDir struct {
	Source, Path string
	// Box は、見せるコンテナの名前（domain.Box.Name）。空なら、どのコンテナにも見せる。
	Box string
	// Writable は、コンテナから書けるようにするか。false なら読み取り専用。
	Writable bool
}

// mountOption は、d を見せる docker の --mount の値。--volume と違い、Source がなければ docker はエラーにする（空の
// ディレクトリを作らない）。値は CSV で、パスに「,」や「"」があってもよいように、項目を引用符で囲む。
func (d HostDir) mountOption() string {
	quote := func(s string) string {
		if !strings.ContainsAny(s, ",\"\r\n") {
			return s
		}
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	fields := []string{"type=bind", quote("source=" + d.Source), quote("target=" + d.Path)}
	if !d.Writable {
		fields = append(fields, "readonly")
	}
	return strings.Join(fields, ",")
}

// Environment は port.Environment のコンテナの実装。
type Environment struct {
	run              Runner
	hostDirs         []HostDir
	command          func(domain.BoxSet, domain.Box) []string
	writeCredentials func(string, domain.AgentCredentials) error
}

var _ port.Environment = (*Environment)(nil)

// New は Environment を返す。作るだけでは docker を動かさない。
func New(cfg Config) (*Environment, error) {
	if cfg.Command == nil || cfg.WriteCredentials == nil {
		return nil, fmt.Errorf("container: Command and WriteCredentials are required: %w", domain.ErrInvalidArgument)
	}
	run := cfg.Run
	if run == nil {
		run = execRunner(cmp.Or(cfg.Docker, "docker"))
	}
	for _, d := range cfg.HostDirs {
		if err := d.validate(); err != nil {
			return nil, err
		}
	}
	return &Environment{run: run, hostDirs: slices.Clone(cfg.HostDirs), command: cfg.Command, writeCredentials: cfg.WriteCredentials}, nil
}

func (d HostDir) validate() error {
	if !filepath.IsAbs(d.Source) || !filepath.IsAbs(d.Path) {
		return fmt.Errorf("container: host directory %q at %q: both must be absolute paths: %w", d.Source, d.Path, domain.ErrInvalidArgument)
	}
	return nil
}

func execRunner(docker string) Runner {
	return func(ctx context.Context, args ...string) ([]byte, error) {
		var stdout, stderr bytes.Buffer
		cmd := exec.CommandContext(ctx, docker, args...)
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("%s %s: %w: %s", docker, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
		}
		return stdout.Bytes(), nil
	}
}

// Create は port.Environment を満たす。すべてのコンテナをコンテナで作る。ほかの種類のコンテナや、「-」で始まるイメージの
// 名前のコンテナがあれば、docker を呼ばず、何も作らずに domain.ErrInvalidArgument を返す。同じ名前のコンテナが
// この組のものでなければ、何も変えずに domain.ErrAlreadyExists を返す。コンテナが別の定義で残っているか、
// 作ったときのイメージがいまのイメージ（同じ名前で作り直したもの）と違うか、証明書と鍵が作ったときと違えば、
// そのコンテナを消して作り直す。どれも変わらないコンテナは、動いていればそのままにし、止まっていれば起動する
// （2回目の `up` でクラスタを止めない。Issue #443）。volume は残すので、ボリュームの中のデータは続けて使える。
func (e *Environment) Create(ctx context.Context, set domain.BoxSet) (domain.Endpoints, error) {
	if err := validate(set); err != nil {
		return domain.Endpoints{}, err
	}
	images := map[string]string{}
	current := make([]containerState, len(set.Boxes))
	for i, b := range set.Boxes {
		st, err := e.inspect(ctx, containerName(set, b))
		if err != nil {
			return domain.Endpoints{}, err
		}
		if st.exists && st.set != set.Name {
			return domain.Endpoints{}, fmt.Errorf("container: %s is not a box of %s: %w", containerName(set, b), set.Name, domain.ErrAlreadyExists)
		}
		if st.exists {
			if _, ok := images[b.Image]; !ok {
				id, err := e.imageID(ctx, b.Image)
				if err != nil {
					return domain.Endpoints{}, err
				}
				images[b.Image] = id
			}
			st.stale = st.definition != e.definition(set, b) || st.image != images[b.Image] ||
				st.credentials != credentialsHash(set.Credentials[b.Name])
		}
		current[i] = st
	}
	if err := e.ensureNetwork(ctx, set); err != nil {
		return domain.Endpoints{}, err
	}
	for _, v := range set.Volumes {
		if err := e.ensureVolume(ctx, set, v.Name); err != nil {
			return domain.Endpoints{}, err
		}
	}
	for i, b := range set.Boxes {
		if err := e.up(ctx, set, b, current[i]); err != nil {
			return domain.Endpoints{}, err
		}
	}
	return endpoints(set), nil
}

func validate(set domain.BoxSet) error {
	if set.Name == "" || set.Network == "" {
		return fmt.Errorf("container: the set needs a name and a network: %w", domain.ErrInvalidArgument)
	}
	for _, b := range set.Boxes {
		if b.Kind != domain.BoxContainer || b.Image == "" {
			return fmt.Errorf("container: box %q is %q, want a container with an image: %w", b.Name, b.Kind, domain.ErrInvalidArgument)
		}
		// イメージの名前は docker の引数にそのまま並べるので、「-」で始まると docker はオプションとして読む。
		if strings.HasPrefix(b.Image, "-") {
			return fmt.Errorf("container: box %q has image %q, which docker would read as an option: %w", b.Name, b.Image, domain.ErrInvalidArgument)
		}
	}
	return nil
}

// up は、コンテナがなければ作って証明書と鍵を置き、起動する。古い（定義、イメージ、証明書と鍵のどれかが
// 違う）コンテナは消して作り直す。変わっていないコンテナは、動いていれば何もしない（起動し直さない）。止まって
// いれば起動する（証明書と鍵は作ったときに置いたものがコンテナの中に残っている）。
func (e *Environment) up(ctx context.Context, set domain.BoxSet, b domain.Box, st containerState) error {
	name := containerName(set, b)
	if st.stale {
		if _, err := e.run(ctx, "container", "rm", "--force", name); err != nil && !notFound(err) {
			return err
		}
		st = containerState{}
	}
	if !st.exists {
		args := append([]string{"container", "create"}, e.createOptions(set, b)...)
		args = append(append(args, b.Image), e.command(set, b)...)
		if _, err := e.run(ctx, args...); err != nil {
			return err
		}
		if creds, ok := set.Credentials[b.Name]; ok {
			if err := e.copyCredentials(ctx, name, creds); err != nil {
				// 作ったコンテナには今回の証明書と鍵のハッシュのラベルが付いているので、残すと次の up で
				// 変わっていないコンテナと見なし、証明書と鍵がないまま起動してしまう。消して次の up で作り直す。
				// 呼び出し側の ctx が切れていても消せるように、切れない ctx で消す。
				_, rmErr := e.run(context.WithoutCancel(ctx), "container", "rm", "--force", name)
				return errors.Join(err, rmErr)
			}
		}
	}
	if st.running {
		return nil
	}
	_, err := e.run(ctx, "container", "start", name)
	return err
}

// createOptions は、コンテナを作るときの docker の引数（イメージの前まで）を返す。
func (e *Environment) createOptions(set domain.BoxSet, b domain.Box) []string {
	return append(e.options(set, b),
		"--label", labelDefinition+"="+e.definition(set, b),
		"--label", labelCredentials+"="+credentialsHash(set.Credentials[b.Name]))
}

// options は、定義のラベルを除いた、コンテナを作るときの docker の引数を返す。
func (e *Environment) options(set domain.BoxSet, b domain.Box) []string {
	args := boxOptions(set, b)
	for _, d := range e.hostDirs {
		if d.Box == "" || d.Box == b.Name {
			args = append(args, "--mount", d.mountOption())
		}
	}
	return args
}

// boxOptions は、options のうち、コンテナの定義だけで決まるもの。
func boxOptions(set domain.BoxSet, b domain.Box) []string {
	args := []string{
		"--name", containerName(set, b),
		"--hostname", b.Name,
		"--network", networkName(set),
		"--network-alias", b.Name,
		"--label", labelSet + "=" + set.Name,
		"--label", labelBox + "=" + b.Name,
		// エージェント（PID 1）が異常で終わったときだけ、Docker がコンテナを起動し直す。止めたときや、Docker や Mac を
		// 起動し直したときは、自動で再起動しない（docs/decisions/0018-box-restart.md）。
		"--restart", "on-failure",
	}
	if b.CPUs > 0 {
		args = append(args, "--cpus", strconv.Itoa(b.CPUs))
	}
	if b.MemoryMiB > 0 {
		args = append(args, "--memory", strconv.Itoa(b.MemoryMiB)+"m")
	}
	for _, m := range b.Mounts {
		args = append(args, "--volume", volumeSpec(set, m))
	}
	for _, p := range b.Permissions {
		switch p {
		case domain.PermissionEBPF:
			args = append(args, "--cap-add", "BPF", "--cap-add", "PERFMON", "--volume", tracefs+":"+tracefs)
		case domain.PermissionPtrace:
			args = append(args, "--cap-add", "SYS_PTRACE")
		case domain.PermissionPodNetwork:
			// Box の /proc/sys は書けないので、ip_forward（Pod から Service を通してほかの Pod に届けるため）と
			// route_localnet（kube-proxy の iptables のモードが、起動のときに 1 であることを求める）はコンテナを作る
			// ときに決める。route_localnet に必ず書き込むバージョンの kube-proxy のために、このファイルだけを書ける
			// ようにするのは、エージェントが行う（kaidoku-dev agent の -writable-sysctl）。
			args = append(args, "--cap-add", "NET_ADMIN", "--cap-add", "SYS_ADMIN",
				"--sysctl", "net.ipv4.ip_forward=1", "--sysctl", "net.ipv4.conf.all.route_localnet=1")
		}
	}
	// 外に出すポートは、UI と Box.HostPorts だけで、Mac の localhost だけに出す（CLAUDE.md の「構造の決まり」）。
	ports := slices.Clone(b.HostPorts)
	if ui := uiPort(set, b); ui > 0 {
		ports = append(ports, ui)
	}
	for _, p := range ports {
		args = append(args, "--publish", "127.0.0.1:"+strconv.Itoa(p)+":"+strconv.Itoa(p))
	}
	return args
}

// volumeSpec は、ボリュームの置き方 m の、docker の --volume の値。
func volumeSpec(set domain.BoxSet, m domain.Mount) string {
	spec := volumeName(set, m.Volume) + ":" + m.Path
	if m.ReadOnly {
		spec += ":ro"
	}
	return spec
}

// copyCredentials は、creds を一時ディレクトリの中の CredentialsDir と同じパスに書き、コンテナの / に複製する。
// docker cp は置き先の親のディレクトリがないと断るので、/ から下を丸ごと複製して、途中のディレクトリも作らせる。
// 置き先のディレクトリは所有者だけが読める権限にする。
func (e *Environment) copyCredentials(ctx context.Context, name string, creds domain.AgentCredentials) error {
	root, err := os.MkdirTemp("", "kaidoku-credentials-")
	if err != nil {
		return fmt.Errorf("container: credentials: %w", err)
	}
	defer os.RemoveAll(root)
	dir := filepath.Join(root, filepath.FromSlash(CredentialsDir))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("container: credentials: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("container: credentials: %w", err)
	}
	if err := e.writeCredentials(dir, creds); err != nil {
		return fmt.Errorf("container: credentials of %s: %w", name, err)
	}
	_, err = e.run(ctx, "container", "cp", root+"/.", name+":/")
	return err
}

func (e *Environment) ensureNetwork(ctx context.Context, set domain.BoxSet) error {
	name := networkName(set)
	if _, err := e.run(ctx, "network", "inspect", "--format", "{{.Name}}", name); err == nil {
		return nil
	} else if !notFound(err) {
		return err
	}
	_, err := e.run(ctx, "network", "create", "--label", labelSet+"="+set.Name, name)
	return err
}

func (e *Environment) ensureVolume(ctx context.Context, set domain.BoxSet, volume string) error {
	_, err := e.run(ctx, "volume", "create", "--label", labelSet+"="+set.Name, volumeName(set, volume))
	return err
}

// Task は、コンテナを1つ作って動かし、終わったら消す仕事。ネットワークにはつながない。
type Task struct {
	// Name は、コンテナの名前。組の中で、コンテナの名前と重ならないものにする。
	Name  string
	Image string
	// Mounts は、組のボリュームの置き方。まだなければ作る。
	Mounts []domain.Mount
	// HostDir は、見せる docker を動かす側のディレクトリ。Box は使わない。
	HostDir HostDir
	Command []string
}

// Run は、組 set のボリュームを使う仕事 t を動かし、標準出力を返す。失敗したら、標準エラーの中身を含むエラーを返す。
// ctx が切れても、失敗しても、コンテナを消してから戻る（docker の CLI を止めるだけでは、コンテナは動き続けるため）。前の Run が途中で
// 落ちて残したコンテナがあれば、先に消す。
func (e *Environment) Run(ctx context.Context, set domain.BoxSet, t Task) ([]byte, error) {
	if t.Name == "" || t.Image == "" || strings.HasPrefix(t.Image, "-") {
		return nil, fmt.Errorf("container: task has name %q and image %q: %w", t.Name, t.Image, domain.ErrInvalidArgument)
	}
	if err := t.HostDir.validate(); err != nil {
		return nil, err
	}
	name := containerName(set, domain.Box{Name: t.Name})
	remove := func(ctx context.Context) error {
		if _, err := e.run(ctx, "container", "rm", "--force", name); err != nil && !notFound(err) {
			return err
		}
		return nil
	}
	if err := remove(ctx); err != nil {
		return nil, err
	}
	args := []string{"container", "run", "--rm", "--name", name, "--network", "none", "--label", labelSet + "=" + set.Name, "--mount", t.HostDir.mountOption()}
	for _, m := range t.Mounts {
		if err := e.ensureVolume(ctx, set, m.Volume); err != nil {
			return nil, err
		}
		args = append(args, "--volume", volumeSpec(set, m))
	}
	out, err := e.run(ctx, append(append(args, t.Image), t.Command...)...)
	if err != nil {
		return nil, errors.Join(err, remove(context.WithoutCancel(ctx)))
	}
	return out, nil
}

// Pause は、組 set のコンテナ box が動いていれば止め、もう一度動かす関数を返す。コンテナがないか、止まっていれば何もせず、返す関数も
// 何もしない。同じ名前のコンテナがこの組のものでなければ、domain.ErrAlreadyExists を返す。
func (e *Environment) Pause(ctx context.Context, set domain.BoxSet, box string) (resume func(context.Context) error, err error) {
	nothing := func(context.Context) error { return nil }
	name := containerName(set, domain.Box{Name: box})
	st, err := e.inspect(ctx, name)
	if err != nil {
		return nil, err
	}
	if st.exists && st.set != set.Name {
		return nil, fmt.Errorf("container: %s is not a box of %s: %w", name, set.Name, domain.ErrAlreadyExists)
	}
	if !st.running {
		return nothing, nil
	}
	if _, err := e.run(ctx, "container", "stop", name); err != nil {
		return nil, err
	}
	return func(ctx context.Context) error {
		_, err := e.run(ctx, "container", "start", name)
		return err
	}, nil
}

// Destroy は port.Environment を満たす。ないものは飛ばす。volume は scope が domain.DestroyWithData のときだけ消す。
func (e *Environment) Destroy(ctx context.Context, set domain.BoxSet, scope domain.DestroyScope) error {
	var errs []error
	ignoreMissing := func(_ []byte, err error) {
		if err != nil && !notFound(err) {
			errs = append(errs, err)
		}
	}
	for _, b := range set.Boxes {
		ignoreMissing(e.run(ctx, "container", "rm", "--force", containerName(set, b)))
	}
	if scope == domain.DestroyWithData {
		for _, v := range set.Volumes {
			ignoreMissing(e.run(ctx, "volume", "rm", "--force", volumeName(set, v.Name)))
		}
	}
	ignoreMissing(e.run(ctx, "network", "rm", networkName(set)))
	return errors.Join(errs...)
}

// Status は port.Environment を満たす。
func (e *Environment) Status(ctx context.Context, set domain.BoxSet) (map[string]domain.BoxState, error) {
	out := make(map[string]domain.BoxState, len(set.Boxes))
	for _, b := range set.Boxes {
		st, err := e.inspect(ctx, containerName(set, b))
		if err != nil {
			return nil, err
		}
		out[b.Name] = st.state()
	}
	return out, nil
}

// containerState は、1つのコンテナの見つけた状態。
type containerState struct {
	exists, running bool
	// set、definition、credentials はラベルの値（組の名前、定義のハッシュ、証明書と鍵のハッシュ）。image は
	// 作ったときのイメージの ID。
	set, definition, credentials, image string
	// stale は、定義、イメージ、証明書と鍵のどれかがいまのコンテナと違い、作り直すコンテナであること（Create が決める）。
	stale bool
}

func (s containerState) state() domain.BoxState {
	switch {
	case !s.exists:
		return domain.BoxNotCreated
	case s.running:
		return domain.BoxRunning
	default:
		return domain.BoxStopped
	}
}

func (e *Environment) inspect(ctx context.Context, name string) (containerState, error) {
	out, err := e.run(ctx, "container", "inspect", "--format", `{{json .State.Running}} {{json .Image}} {{json .Config.Labels}}`, name)
	if notFound(err) {
		return containerState{}, nil
	}
	if err != nil {
		return containerState{}, err
	}
	fields := strings.SplitN(strings.TrimSpace(string(out)), " ", 3)
	if len(fields) != 3 {
		return containerState{}, fmt.Errorf("container: unexpected inspect output for %s: %q", name, out)
	}
	var image string
	if err := json.Unmarshal([]byte(fields[1]), &image); err != nil {
		return containerState{}, fmt.Errorf("container: image of %s: %w", name, err)
	}
	var l map[string]string
	if err := json.Unmarshal([]byte(fields[2]), &l); err != nil {
		return containerState{}, fmt.Errorf("container: labels of %s: %w", name, err)
	}
	return containerState{exists: true, running: fields[0] == "true", set: l[labelSet], definition: l[labelDefinition], credentials: l[labelCredentials], image: image}, nil
}

// imageID は、いまの image（名前）の ID を返す。イメージがなければ空を返す（作り直すときに docker が取りに行くか、
// 作れずに失敗する）。
func (e *Environment) imageID(ctx context.Context, image string) (string, error) {
	out, err := e.run(ctx, "image", "inspect", "--format", `{{json .Id}}`, image)
	if notFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var id string
	if err := json.Unmarshal(bytes.TrimSpace(out), &id); err != nil {
		return "", fmt.Errorf("container: id of image %s: %w", image, err)
	}
	return id, nil
}

// notFound は、docker が対象（コンテナ、volume、ネットワーク）がないと答えたかを返す。
func notFound(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no such") || strings.Contains(msg, "not found")
}

// definition は、コンテナの定義（作るときの引数、イメージ、コマンド）のハッシュ。証明書と鍵は含めない。
func (e *Environment) definition(set domain.BoxSet, b domain.Box) string {
	data, err := json.Marshal([][]string{e.options(set, b), {b.Image}, e.command(set, b)})
	if err != nil {
		panic(err) // 文字列のスライスの JSON は失敗しない。
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
}

// credentialsHash は、コンテナに置く証明書と鍵のハッシュ。中身が同じなら同じ値になる（JSON の map のキーは並べ替えられる）。
// ハッシュから鍵は戻せないので、ラベルに置いてよい。
func credentialsHash(c domain.AgentCredentials) string {
	data, err := json.Marshal(c)
	if err != nil {
		panic(err) // バイト列と文字列の map だけの構造体の JSON は失敗しない。
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
}

func endpoints(set domain.BoxSet) domain.Endpoints {
	ep := domain.Endpoints{Agents: make(map[string]string, len(set.Boxes))}
	for _, b := range set.Boxes {
		ep.Agents[b.Name] = net.JoinHostPort(b.Name, strconv.Itoa(set.AgentPort))
	}
	if set.UIPort > 0 {
		ep.UI = net.JoinHostPort("127.0.0.1", strconv.Itoa(set.UIPort))
	}
	for _, b := range set.Boxes {
		for _, p := range b.HostPorts {
			if ep.HostPorts == nil {
				ep.HostPorts = map[int]string{}
			}
			ep.HostPorts[p] = net.JoinHostPort("127.0.0.1", strconv.Itoa(p))
		}
	}
	return ep
}

// uiPort は、コンテナがバックエンドを持ち、組に UI のポートがあれば、その番号を返す。
func uiPort(set domain.BoxSet, b domain.Box) int {
	if b.Holds(domain.Workload{Kind: domain.WorkloadBackend}) {
		return set.UIPort
	}
	return 0
}

func containerName(set domain.BoxSet, b domain.Box) string { return set.Name + "-" + b.Name }
func volumeName(set domain.BoxSet, v string) string        { return set.Name + "-" + v }
func networkName(set domain.BoxSet) string                 { return set.Name + "-" + set.Network }
