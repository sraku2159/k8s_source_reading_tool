package container_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/container"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// fakeDocker は、container が使う docker のコマンドだけを覚えたフェイク。コンテナ、volume、ネットワークを名前で持つ。
type fakeDocker struct {
	mu         sync.Mutex
	containers map[string]*fakeContainer
	volumes    map[string]bool
	networks   map[string]bool
	// images は、イメージの名前から ID へ。ないイメージの ID は "sha256:" と名前にする。
	images map[string]string
	calls  [][]string
}

type fakeContainer struct {
	args     []string // create の引数
	image    string   // 作ったときのイメージの ID
	labels   map[string]string
	running  bool
	restarts int
	// files は、cp で置いたファイルの、コンテナの中のパスから中身へ。
	files map[string]string
}

func newFakeDocker() *fakeDocker {
	return &fakeDocker{containers: map[string]*fakeContainer{}, volumes: map[string]bool{}, networks: map[string]bool{}, images: map[string]string{}}
}

func (d *fakeDocker) run(_ context.Context, args ...string) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, args)
	noSuch := func(what, name string) error { return fmt.Errorf("Error: No such %s: %s", what, name) }
	switch {
	case len(args) >= 2 && args[0] == "container" && args[1] == "inspect":
		name := args[len(args)-1]
		c, ok := d.containers[name]
		if !ok {
			return nil, noSuch("container", name)
		}
		var labels []string
		for _, k := range slices.Sorted(maps.Keys(c.labels)) {
			labels = append(labels, fmt.Sprintf("%q:%q", k, c.labels[k]))
		}
		return fmt.Appendf(nil, "%t %q {%s}\n", c.running, c.image, strings.Join(labels, ",")), nil
	case len(args) >= 2 && args[0] == "image" && args[1] == "inspect":
		return fmt.Appendf(nil, "%q\n", d.imageID(args[len(args)-1])), nil
	case len(args) >= 2 && args[0] == "container" && args[1] == "create":
		c := &fakeContainer{args: args[2:], labels: map[string]string{}, files: map[string]string{}}
		var name string
		for i := 2; i < len(args)-1; i++ {
			switch args[i] {
			case "--name":
				name = args[i+1]
			case "--label":
				k, v, _ := strings.Cut(args[i+1], "=")
				c.labels[k] = v
			case "--network":
				if !d.networks[args[i+1]] {
					return nil, fmt.Errorf("network %s not found", args[i+1])
				}
			case "--volume":
				vol, _, _ := strings.Cut(args[i+1], ":")
				if !strings.HasPrefix(vol, "/") && !d.volumes[vol] {
					return nil, fmt.Errorf("volume %s was not created", vol)
				}
			}
		}
		c.image = d.imageID(imageArg(args[2:]))
		if _, dup := d.containers[name]; dup {
			return nil, fmt.Errorf("Conflict. The container name %q is already in use", name)
		}
		d.containers[name] = c
		return []byte("id\n"), nil
	case len(args) == 3 && args[0] == "container" && (args[1] == "start" || args[1] == "restart"):
		c, ok := d.containers[args[2]]
		if !ok {
			return nil, noSuch("container", args[2])
		}
		if args[1] == "restart" {
			c.restarts++
		}
		c.running = true
		return nil, nil
	case len(args) == 4 && args[0] == "container" && args[1] == "cp":
		name, dest, _ := strings.Cut(args[3], ":")
		c, ok := d.containers[name]
		if !ok {
			return nil, noSuch("container", name)
		}
		src := strings.TrimSuffix(args[2], "/.")
		err := filepath.WalkDir(src, func(path string, e os.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(src, path)
			if err != nil {
				return err
			}
			c.files[filepath.Join(dest, filepath.ToSlash(rel))] = string(b)
			return nil
		})
		return nil, err
	case len(args) == 4 && args[0] == "container" && args[1] == "rm":
		delete(d.containers, args[3])
		return nil, nil
	case len(args) >= 3 && args[0] == "volume" && args[1] == "create":
		d.volumes[args[len(args)-1]] = true
		return nil, nil
	case len(args) == 4 && args[0] == "volume" && args[1] == "rm":
		delete(d.volumes, args[3])
		return nil, nil
	case len(args) >= 3 && args[0] == "network" && args[1] == "inspect":
		if !d.networks[args[len(args)-1]] {
			return nil, fmt.Errorf("Error response from daemon: network %s not found", args[len(args)-1])
		}
		return nil, nil
	case len(args) >= 3 && args[0] == "network" && args[1] == "create":
		d.networks[args[len(args)-1]] = true
		return nil, nil
	case len(args) == 3 && args[0] == "network" && args[1] == "rm":
		if !d.networks[args[2]] {
			return nil, fmt.Errorf("Error response from daemon: network %s not found", args[2])
		}
		delete(d.networks, args[2])
		return nil, nil
	}
	return nil, fmt.Errorf("fake docker: unexpected command %q", args)
}

// imageID は、イメージ name のいまの ID を返す（d.mu を持って呼ぶ）。
func (d *fakeDocker) imageID(name string) string {
	if id, ok := d.images[name]; ok {
		return id
	}
	return "sha256:" + name
}

// imageArg は、create の引数（OPTIONS IMAGE COMMAND...）からイメージを返す。値をとるオプションは値を飛ばす。
func imageArg(args []string) string {
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "--") {
			return args[i]
		}
		i++
	}
	return ""
}

// setImage は、イメージ name を作り直したことにする（ID を id にする）。
func (d *fakeDocker) setImage(name, id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.images[name] = id
}

// countCalls は、docker のコマンドが prefix で始まる呼び出しの数を返す。
func (d *fakeDocker) countCalls(prefix ...string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, c := range d.calls {
		if len(c) >= len(prefix) && slices.Equal(c[:len(prefix)], prefix) {
			n++
		}
	}
	return n
}

func (d *fakeDocker) container(name string) (*fakeContainer, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	c, ok := d.containers[name]
	return c, ok
}

func testSet() domain.BoxSet {
	backend := domain.Box{
		Name: "backend", Kind: domain.BoxContainer, Provider: container.Name, Image: "kaidoku-dev:test",
		Workloads: []domain.Workload{{Kind: domain.WorkloadBackend}},
		Mounts:    []domain.Mount{{Volume: "sources", Path: "/var/lib/kaidoku/sources"}},
	}
	etcd := domain.Box{
		Name: "etcd-0", Kind: domain.BoxContainer, Provider: container.Name, Image: "kaidoku-dev:test",
		CPUs: 2, MemoryMiB: 2048,
		Workloads:   []domain.Workload{domain.ComponentWorkload("etcd", 0)},
		Mounts:      []domain.Mount{{Volume: "sources", Path: "/var/lib/kaidoku/sources", ReadOnly: true}},
		Permissions: []domain.Permission{domain.PermissionEBPF, domain.PermissionPtrace},
	}
	return domain.BoxSet{
		Name: "kaidoku-test", Provider: container.Name, Network: "inner", AgentPort: 7070, UIPort: 8080,
		Boxes: []domain.Box{backend, etcd}, Volumes: []domain.Volume{{Name: "sources"}},
		Credentials: map[string]domain.AgentCredentials{
			"backend": {CA: []byte("ca"), Cert: []byte("backend-cert"), Key: []byte("backend-key")},
			"etcd-0":  {CA: []byte("ca"), Cert: []byte("etcd-cert"), Key: []byte("etcd-key")},
		},
	}
}

func agentCommand(set domain.BoxSet, b domain.Box) []string {
	return []string{"kaidoku-dev", "agent", "-credentials", container.CredentialsDir, "-listen", fmt.Sprintf(":%d", set.AgentPort), "-box", b.Name}
}

// writeCredentials は、試験用に証明書と鍵をファイルに書く（本物は agentrpc.WriteCredentials）。
func writeCredentials(dir string, c domain.AgentCredentials) error {
	return errors.Join(
		os.WriteFile(filepath.Join(dir, "ca.crt"), c.CA, 0o644),
		os.WriteFile(filepath.Join(dir, "agent.crt"), c.Cert, 0o644),
		os.WriteFile(filepath.Join(dir, "agent.key"), c.Key, 0o600),
	)
}

func newEnvironment(t *testing.T, d *fakeDocker) *container.Environment {
	t.Helper()
	env, err := container.New(container.Config{Run: d.run, Command: agentCommand, WriteCredentials: writeCredentials})
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func TestContract(t *testing.T) {
	contract.RunEnvironment(t, func(t *testing.T) contract.EnvironmentFixture {
		set := testSet()
		set.Boxes = slices.Clone(set.Boxes)
		set.Boxes[1].HostPorts = []int{2379}
		changed := set
		changed.Boxes = slices.Clone(set.Boxes)
		changed.Boxes[1].Image = "kaidoku-dev:other"
		return contract.EnvironmentFixture{Environment: newEnvironment(t, newFakeDocker()), Set: set, Changed: changed}
	})
}

// コンテナは構成の名前で区切ったコンテナになり、権限、上限、ボリューム、UI のポートを docker の引数に読み替える。
func TestCreateTranslatesTheBox(t *testing.T) {
	d := newFakeDocker()
	env := newEnvironment(t, d)
	set := testSet()
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatalf("Create: %v", err)
	}
	etcd, ok := d.container("kaidoku-test-etcd-0")
	if !ok {
		t.Fatal("no container kaidoku-test-etcd-0")
	}
	joined := strings.Join(etcd.args, " ")
	for _, want := range []string{
		"--hostname etcd-0", "--network kaidoku-test-inner", "--network-alias etcd-0",
		"--restart on-failure",
		"--cpus 2", "--memory 2048m",
		"--volume kaidoku-test-sources:/var/lib/kaidoku/sources:ro",
		"--cap-add BPF --cap-add PERFMON --volume /sys/kernel/tracing:/sys/kernel/tracing",
		"--cap-add SYS_PTRACE",
		"kaidoku-dev:test kaidoku-dev agent -credentials " + container.CredentialsDir,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("create of etcd-0 lacks %q:\n%s", want, joined)
		}
	}
	for _, unwanted := range []string{"--publish", "docker.sock", "--privileged", "SYS_ADMIN", "--restart always", "--restart unless-stopped"} {
		if strings.Contains(joined, unwanted) {
			t.Errorf("create of etcd-0 has %q:\n%s", unwanted, joined)
		}
	}
	backend, _ := d.container("kaidoku-test-backend")
	if got := strings.Join(backend.args, " "); !strings.Contains(got, "--publish 127.0.0.1:8080:8080") {
		t.Errorf("the backend does not publish the UI port on the loopback only:\n%s", got)
	}
	if got := strings.Join(backend.args, " "); !strings.Contains(got, "--restart on-failure") {
		t.Errorf("the backend is not restarted when its process fails:\n%s", got)
	}
	if got := etcd.files[container.CredentialsDir+"/agent.key"]; got != "etcd-key" {
		t.Errorf("etcd-0 has key %q, want its own key", got)
	}
}

// HostDirs は、どのコンテナにも読み取り専用で見せ、変えるとコンテナを作り直す。
func TestCreateShowsHostDirsReadOnly(t *testing.T) {
	d := newFakeDocker()
	create := func(dirs ...container.HostDir) {
		t.Helper()
		env, err := container.New(container.Config{Run: d.run, Command: agentCommand, WriteCredentials: writeCredentials, HostDirs: dirs})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := env.Create(t.Context(), testSet()); err != nil {
			t.Fatal(err)
		}
	}
	create()
	create(container.HostDir{Source: `/Users/me/my "defs", old`, Path: "/etc/kaidoku/definitions"})
	for _, name := range []string{"kaidoku-test-backend", "kaidoku-test-etcd-0"} {
		c, ok := d.container(name)
		if !ok {
			t.Fatalf("no container %s", name)
		}
		i := slices.Index(c.args, "--mount")
		if want := `type=bind,"source=/Users/me/my ""defs"", old",target=/etc/kaidoku/definitions,readonly`; i < 0 || c.args[i+1] != want {
			t.Errorf("%s: args %q lack --mount %s", name, c.args, want)
		}
	}
	if _, err := container.New(container.Config{Command: agentCommand, WriteCredentials: writeCredentials, HostDirs: []container.HostDir{{Source: "defs", Path: "/x"}}}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("New with a relative source = %v, want ErrInvalidArgument", err)
	}
}

// 同じ定義と同じ証明書と鍵で2回目の Create をしても、動いているコンテナには何もしない（起動し直さず、証明書と鍵も
// 置き直さない）。2回目の `up` でクラスタを止めないため（Issue #443）。
func TestCreateAgainLeavesUnchangedBoxesRunning(t *testing.T) {
	d := newFakeDocker()
	env := newEnvironment(t, d)
	set := testSet()
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatalf("Create: %v", err)
	}
	before := len(d.calls)
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatalf("second Create: %v", err)
	}
	for _, c := range d.calls[before:] {
		if len(c) > 1 && c[0] == "container" && slices.Contains([]string{"create", "rm", "cp", "start", "restart"}, c[1]) {
			t.Errorf("the second Create ran %q, want no change to the running containers", c)
		}
	}
	for _, b := range set.Boxes {
		c, _ := d.container("kaidoku-test-" + b.Name)
		if !c.running || c.restarts != 0 {
			t.Errorf("box %s: running %v, %d restarts, want running and never restarted", b.Name, c.running, c.restarts)
		}
	}
}

// Box.HostPorts のポートは Mac の localhost だけに同じ番号で出し、変えるとコンテナを作り直す（Issue #541）。
func TestCreatePublishesHostPortsOnTheLoopback(t *testing.T) {
	d := newFakeDocker()
	env := newEnvironment(t, d)
	if _, err := env.Create(t.Context(), testSet()); err != nil {
		t.Fatalf("Create: %v", err)
	}
	set := testSet()
	set.Boxes[1].HostPorts = []int{2379}
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatalf("Create with a host port: %v", err)
	}
	etcd, _ := d.container("kaidoku-test-etcd-0")
	got := strings.Join(etcd.args, " ")
	if !strings.Contains(got, "--publish 127.0.0.1:2379:2379") || strings.Contains(got, "8080") {
		t.Errorf("etcd-0 was not made again to publish only its host port on the loopback:\n%s", got)
	}
}

// 止まっているコンテナは、定義と証明書と鍵が同じなら、作り直さずに起動する（証明書と鍵はコンテナの中に残っている）。
func TestCreateStartsAStoppedUnchangedBox(t *testing.T) {
	d := newFakeDocker()
	env := newEnvironment(t, d)
	set := testSet()
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatalf("Create: %v", err)
	}
	etcd, _ := d.container("kaidoku-test-etcd-0")
	etcd.running = false
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatalf("second Create: %v", err)
	}
	if n := d.countCalls("container", "start", "kaidoku-test-etcd-0"); n != 2 {
		t.Errorf("etcd-0 was started %d times, want twice (once per Create)", n)
	}
	if n := d.countCalls("container", "create"); n != len(set.Boxes) {
		t.Errorf("%d containers were created, want %d (no re-creation)", n, len(set.Boxes))
	}
	if !etcd.running || etcd.files[container.CredentialsDir+"/agent.key"] != "etcd-key" {
		t.Errorf("etcd-0: running %v, key %q, want running with its key", etcd.running, etcd.files[container.CredentialsDir+"/agent.key"])
	}
}

// 証明書と鍵が変わったコンテナだけを作り直し、新しい証明書と鍵を置く。ほかのコンテナはそのまま動かしておく。
func TestCreateRecreatesABoxWhoseCredentialsChanged(t *testing.T) {
	d := newFakeDocker()
	env := newEnvironment(t, d)
	set := testSet()
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatalf("Create: %v", err)
	}
	set.Credentials = map[string]domain.AgentCredentials{
		"backend": set.Credentials["backend"],
		"etcd-0":  {CA: []byte("ca"), Cert: []byte("etcd-cert2"), Key: []byte("etcd-key2")},
	}
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatalf("second Create: %v", err)
	}
	if n := d.countCalls("container", "rm", "--force", "kaidoku-test-etcd-0"); n != 1 {
		t.Errorf("etcd-0 was removed %d times, want once", n)
	}
	if n := d.countCalls("container", "rm", "--force", "kaidoku-test-backend"); n != 0 {
		t.Errorf("backend was removed %d times, want never (its credentials did not change)", n)
	}
	etcd, _ := d.container("kaidoku-test-etcd-0")
	if !etcd.running || etcd.files[container.CredentialsDir+"/agent.key"] != "etcd-key2" {
		t.Errorf("etcd-0: running %v, key %q, want running with the new key", etcd.running, etcd.files[container.CredentialsDir+"/agent.key"])
	}
	if n := d.countCalls("volume", "rm"); n != 0 {
		t.Errorf("%d volumes were removed, want none", n)
	}
}

// 証明書と鍵を置けなかったコンテナは消す。残すと、ハッシュのラベルが一致するので次の Create で変わっていない
// コンテナと見なされ、証明書と鍵がないまま起動する（PR #471 のレビュー）。
func TestCreateRemovesABoxWhoseCredentialsCouldNotBeCopied(t *testing.T) {
	d := newFakeDocker()
	broken := true
	write := func(dir string, c domain.AgentCredentials) error {
		if broken && string(c.Key) == "etcd-key" {
			return errors.New("disk full")
		}
		return writeCredentials(dir, c)
	}
	env, err := container.New(container.Config{Run: d.run, Command: agentCommand, WriteCredentials: write})
	if err != nil {
		t.Fatal(err)
	}
	set := testSet()
	if _, err := env.Create(t.Context(), set); err == nil {
		t.Fatal("Create succeeded, want the error of writing the credentials")
	}
	if _, ok := d.container("kaidoku-test-etcd-0"); ok {
		t.Error("etcd-0 is left without its credentials, want it removed")
	}
	broken = false
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatalf("second Create: %v", err)
	}
	etcd, ok := d.container("kaidoku-test-etcd-0")
	if !ok || !etcd.running || etcd.files[container.CredentialsDir+"/agent.key"] != "etcd-key" {
		t.Errorf("etcd-0 after the second Create: %+v, want running with its key", etcd)
	}
}

// 定義が変わったコンテナだけを消して作り直し、ほかのコンテナと volume はそのまま使う。
func TestCreateRecreatesOnlyTheChangedBox(t *testing.T) {
	d := newFakeDocker()
	env := newEnvironment(t, d)
	set := testSet()
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatalf("Create: %v", err)
	}
	changed := set
	changed.Boxes = slices.Clone(set.Boxes)
	changed.Boxes[1].MemoryMiB = 4096
	if _, err := env.Create(t.Context(), changed); err != nil {
		t.Fatalf("Create with a changed definition: %v", err)
	}
	if n := d.countCalls("container", "rm", "--force", "kaidoku-test-etcd-0"); n != 1 {
		t.Errorf("etcd-0 was removed %d times, want once", n)
	}
	if n := d.countCalls("container", "rm", "--force", "kaidoku-test-backend"); n != 0 {
		t.Errorf("backend was removed %d times, want never (its definition did not change)", n)
	}
	if n := d.countCalls("volume", "rm"); n != 0 {
		t.Errorf("%d volumes were removed, want none", n)
	}
	etcd, _ := d.container("kaidoku-test-etcd-0")
	if !strings.Contains(strings.Join(etcd.args, " "), "--memory 4096m") || !etcd.running {
		t.Errorf("etcd-0 after the re-creation: running %v, args %q, want running with the new memory", etcd.running, etcd.args)
	}
	if etcd.files[container.CredentialsDir+"/agent.key"] != "etcd-key" {
		t.Errorf("the re-created etcd-0 has key %q, want its key placed again", etcd.files[container.CredentialsDir+"/agent.key"])
	}
}

// 同じ名前のイメージを作り直したら、前のイメージで作ったコンテナを作り直す（docker はコンテナを作ったときの
// イメージを使い続けるため）。
func TestCreateRecreatesABoxWhoseImageWasRebuilt(t *testing.T) {
	d := newFakeDocker()
	env := newEnvironment(t, d)
	set := testSet()
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatalf("Create: %v", err)
	}
	d.setImage("kaidoku-dev:test", "sha256:rebuilt")
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatalf("Create after rebuilding the image: %v", err)
	}
	for _, b := range set.Boxes {
		c, _ := d.container("kaidoku-test-" + b.Name)
		if c.image != "sha256:rebuilt" || !c.running {
			t.Errorf("box %s runs image %q (running %v), want the rebuilt image", b.Name, c.image, c.running)
		}
	}
	if n := d.countCalls("volume", "rm"); n != 0 {
		t.Errorf("%d volumes were removed, want none", n)
	}
}

// 同じ名前のコンテナがこの組のものでなければ、消さずに断る。
func TestCreateRefusesAContainerOfAnotherSet(t *testing.T) {
	d := newFakeDocker()
	env := newEnvironment(t, d)
	set := testSet()
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatalf("Create: %v", err)
	}
	etcd, _ := d.container("kaidoku-test-etcd-0")
	etcd.labels["io.kaidoku.set"] = "someone-else"
	before := len(d.calls)
	if _, err := env.Create(t.Context(), set); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("Create over another set's container: %v, want ErrAlreadyExists", err)
	}
	for _, c := range d.calls[before:] {
		if c[1] != "inspect" {
			t.Errorf("Create over another set's container ran %q", c)
		}
	}
}

// デフォルトの Destroy は volume を残し、DestroyWithData のときだけ消す。
func TestDestroyKeepsTheVolumesUnlessWithData(t *testing.T) {
	d := newFakeDocker()
	env := newEnvironment(t, d)
	set := testSet()
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := env.Destroy(t.Context(), set, domain.DestroyBoxes); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
	if _, ok := d.container("kaidoku-test-etcd-0"); ok {
		t.Error("etcd-0 is left after Destroy")
	}
	if !d.volumes["kaidoku-test-sources"] {
		t.Error("Destroy removed the volume, want it kept")
	}
	if err := env.Destroy(t.Context(), set, domain.DestroyWithData); err != nil {
		t.Fatalf("Destroy with the data: %v", err)
	}
	if d.volumes["kaidoku-test-sources"] {
		t.Error("Destroy with the data left the volume")
	}
}

// 「-」で始まるイメージの名前は docker がオプションとして読むので、docker を1度も呼ばずに断る。
func TestCreateRejectsAnImageStartingWithADash(t *testing.T) {
	for _, image := range []string{"-", "-v", "--privileged"} {
		t.Run(image, func(t *testing.T) {
			d := newFakeDocker()
			env := newEnvironment(t, d)
			set := testSet()
			set.Boxes = slices.Clone(set.Boxes)
			set.Boxes[1].Image = image
			if _, err := env.Create(t.Context(), set); !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("Create with image %q: got %v, want ErrInvalidArgument", image, err)
			}
			if len(d.calls) != 0 {
				t.Errorf("Create with image %q ran %q, want no docker command", image, d.calls)
			}
		})
	}
}

func TestNewNeedsTheCommandAndCredentialWriter(t *testing.T) {
	if _, err := container.New(container.Config{WriteCredentials: writeCredentials}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("New without Command: %v, want ErrInvalidArgument", err)
	}
	if _, err := container.New(container.Config{Command: agentCommand}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("New without WriteCredentials: %v, want ErrInvalidArgument", err)
	}
}

// Pod を模擬する Node のコンテナだけが、ネットワークの権限と ip_forward、route_localnet を持つ。
func TestCreateGivesPodNetworkToNodeBox(t *testing.T) {
	d := newFakeDocker()
	env := newEnvironment(t, d)
	set := testSet()
	set.Boxes = append(slices.Clone(set.Boxes), domain.Box{
		Name: "node-0", Kind: domain.BoxContainer, Provider: container.Name, Image: "kaidoku-dev:test",
		Permissions: []domain.Permission{domain.PermissionPodNetwork},
	})
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatalf("Create: %v", err)
	}
	node, ok := d.container("kaidoku-test-node-0")
	if !ok {
		t.Fatal("no container kaidoku-test-node-0")
	}
	want := "--cap-add NET_ADMIN --cap-add SYS_ADMIN --sysctl net.ipv4.ip_forward=1 --sysctl net.ipv4.conf.all.route_localnet=1"
	if got := strings.Join(node.args, " "); !strings.Contains(got, want) {
		t.Errorf("create of node-0 lacks %q:\n%s", want, got)
	}
	if got := strings.Join(node.args, " "); strings.Contains(got, "--privileged") {
		t.Errorf("create of node-0 is privileged:\n%s", got)
	}
}
