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

// fakeDocker は、container が使う docker のコマンドだけを覚えた偽物。コンテナ、volume、ネットワークを名前で持つ。
type fakeDocker struct {
	mu         sync.Mutex
	containers map[string]*fakeContainer
	volumes    map[string]bool
	networks   map[string]bool
	calls      [][]string
}

type fakeContainer struct {
	args     []string // create の引数
	labels   map[string]string
	running  bool
	restarts int
	// files は、cp で置いたファイルの、コンテナの中のパスから中身へ。
	files map[string]string
}

func newFakeDocker() *fakeDocker {
	return &fakeDocker{containers: map[string]*fakeContainer{}, volumes: map[string]bool{}, networks: map[string]bool{}}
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
		return fmt.Appendf(nil, "%t {%s}\n", c.running, strings.Join(labels, ",")), nil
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
		changed := set
		changed.Boxes = slices.Clone(set.Boxes)
		changed.Boxes[1].Image = "kaidoku-dev:other"
		return contract.EnvironmentFixture{Environment: newEnvironment(t, newFakeDocker()), Set: set, Changed: changed}
	})
}

// 箱は構成の名前で区切ったコンテナになり、権限、上限、置き場、UI のポートを docker の引数に読み替える。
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
	for _, unwanted := range []string{"--publish", "docker.sock", "--privileged", "SYS_ADMIN"} {
		if strings.Contains(joined, unwanted) {
			t.Errorf("create of etcd-0 has %q:\n%s", unwanted, joined)
		}
	}
	backend, _ := d.container("kaidoku-test-backend")
	if got := strings.Join(backend.args, " "); !strings.Contains(got, "--publish 127.0.0.1:8080:8080") {
		t.Errorf("the backend does not publish the UI port on the loopback only:\n%s", got)
	}
	if got := etcd.files[container.CredentialsDir+"/agent.key"]; got != "etcd-key" {
		t.Errorf("etcd-0 has key %q, want its own key", got)
	}
}

// 同じ定義で作り直すと、コンテナは作り直さず、証明書と鍵を置き換えてエージェントを起動し直す。
func TestCreateAgainReplacesTheCredentials(t *testing.T) {
	d := newFakeDocker()
	env := newEnvironment(t, d)
	set := testSet()
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatalf("Create: %v", err)
	}
	set.Credentials = map[string]domain.AgentCredentials{
		"backend": {CA: []byte("ca2"), Cert: []byte("backend-cert2"), Key: []byte("backend-key2")},
		"etcd-0":  {CA: []byte("ca2"), Cert: []byte("etcd-cert2"), Key: []byte("etcd-key2")},
	}
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatalf("second Create: %v", err)
	}
	etcd, _ := d.container("kaidoku-test-etcd-0")
	if etcd.files[container.CredentialsDir+"/agent.key"] != "etcd-key2" || etcd.restarts != 1 {
		t.Errorf("after the second Create: key %q, %d restarts, want the new key and one restart",
			etcd.files[container.CredentialsDir+"/agent.key"], etcd.restarts)
	}
	creates := 0
	for _, c := range d.calls {
		if len(c) > 1 && c[1] == "create" && c[0] == "container" {
			creates++
		}
	}
	if creates != len(set.Boxes) {
		t.Errorf("%d containers were created, want %d (no re-creation)", creates, len(set.Boxes))
	}
}

// 定義が変わった箱が1つでもあれば、ほかの箱も含めて何も変えない。
func TestCreateWithAChangedDefinitionChangesNothing(t *testing.T) {
	d := newFakeDocker()
	env := newEnvironment(t, d)
	set := testSet()
	if _, err := env.Create(t.Context(), set); err != nil {
		t.Fatalf("Create: %v", err)
	}
	changed := set
	changed.Boxes = slices.Clone(set.Boxes)
	changed.Boxes[1].MemoryMiB = 4096
	before := len(d.calls)
	if _, err := env.Create(t.Context(), changed); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("Create with a changed definition: %v, want ErrAlreadyExists", err)
	}
	for _, c := range d.calls[before:] {
		if c[1] != "inspect" {
			t.Errorf("Create with a changed definition ran %q", c)
		}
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
