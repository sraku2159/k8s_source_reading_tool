package main

import (
	"context"
	"path/filepath"
	"slices"

	etcdbuilder "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/etcd"
	kubebuilder "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/kubernetes"
	diskinventory "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/diskinventory/local"
	sourcebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// diskReferences は、まだ1つもビルドしていないソースで、新しいバージョンを1つビルドするのに使う大きさの参考値。取り出した
// ソース、ビルドのキャッシュ、バイナリの和で、Go と git の履歴は含まない。kubernetes は
// docs/decisions/0036-dynamic-capabilities.md の「ディスク管理」の測定（1つのコンポーネントで約 3 GB）に、ほかの
// コンポーネントの分を足した見当。etcd は #838 の測定（キャッシュ 253 MB）にソースとバイナリの分を足した見当。
var diskReferences = map[domain.SourceName]int64{
	sourcebuiltin.SourceKubernetes: 4 << 30,
	sourcebuiltin.SourceEtcd:       1 << 29,
}

// newDiskReports は、ディスクの使用量の一覧と、ビルドの前の空きの見込みを組み立てる。
func newDiskReports(ctx context.Context, env Env, opts options, cluster *usecase.Cluster, catalog port.ComponentCatalog, traces port.TraceStore, goals *usecase.Goals) (*usecase.DiskReports, error) {
	defs, err := catalog.List(ctx)
	if err != nil {
		return nil, err
	}
	names := make([]domain.ComponentName, 0, len(defs))
	for _, d := range defs {
		names = append(names, d.Name)
	}
	inventory, err := diskinventory.New(diskinventory.Config{
		Root:         env.WorkDir,
		Sources:      filepath.Join(env.WorkDir, "source"),
		BuildOutputs: []string{kubebuilder.OutputDir, etcdbuilder.OutputDir},
		GitCache:     gitCacheDir(env),
		Dirs:         diskDirs(env, names, opts.tools),
	})
	if err != nil {
		return nil, err
	}
	cfg := usecase.DiskReportsConfig{Inventory: inventory, Cluster: cluster, Traces: traces, Goals: goals, References: diskReferences}
	if opts.snapshots != nil {
		cfg.Snapshots = opts.snapshots
	}
	if opts.captures != nil {
		cfg.Captures = opts.captures
	}
	return usecase.NewDiskReports(cfg)
}

// diskDirs は、取り出したソースのほかに大きさを数えるディレクトリ。ないものは、数えるときに飛ばす。
func diskDirs(env Env, components []domain.ComponentName, tools []diskinventory.Dir) []diskinventory.Dir {
	at := func(kind domain.DiskKind, name string) diskinventory.Dir {
		return diskinventory.Dir{Kind: kind, Name: name, Path: filepath.Join(env.WorkDir, name)}
	}
	return slices.Concat(
		binaryDirs(env.WorkDir, components),
		tools,
		[]diskinventory.Dir{
			{Kind: domain.DiskRepository, Path: gitCacheDir(env), Each: true},
			at(domain.DiskNavigator, "gopls-cache"),
			at(domain.DiskNavigator, "gopls-gopath"),
			at(domain.DiskEdits, "edits"),
			at(domain.DiskEdits, "edit-versions"),
			{Kind: domain.DiskTraces, Path: filepath.Join(env.WorkDir, "traces")},
		},
	)
}

// binaryDirs は、componentruntime/process が workDir の下に作る、コンポーネントごとのバイナリのディレクトリ。隣のデータディレクトリは
// 入れない。
func binaryDirs(workDir string, components []domain.ComponentName) []diskinventory.Dir {
	dirs := make([]diskinventory.Dir, 0, len(components))
	for _, c := range components {
		dirs = append(dirs, diskinventory.Dir{Kind: domain.DiskBinary, Name: string(c), Path: filepath.Join(workDir, "components", string(c), "builds")})
	}
	return dirs
}

// sharedTools は、ビルドのコンテナ（名前は build）が共有ボリューム shared に入れたもの。components のバイナリ、mise の Go と
// キャッシュ（Dockerfile の MISE_DATA_DIR）、外部のモジュールのソース（GOMODCACHE）、Delve。コンテナを使わない起動では、mise は使う人のものなので数えない。
func sharedTools(shared, build string, components []domain.ComponentName) []diskinventory.Dir {
	mise := filepath.Join(shared, "mise")
	return append(binaryDirs(filepath.Join(shared, build), components),
		diskinventory.Dir{Kind: domain.DiskGo, Path: filepath.Join(mise, "installs", "go"), Each: true},
		diskinventory.Dir{Kind: domain.DiskDelve, Path: filepath.Join(shared, "tools", "delve"), Each: true},
		diskinventory.Dir{Kind: domain.DiskModules, Path: filepath.Join(shared, "gomodcache")},
		diskinventory.Dir{Kind: domain.DiskToolCache, Name: "cache", Path: filepath.Join(mise, "cache")},
		diskinventory.Dir{Kind: domain.DiskToolCache, Name: "downloads", Path: filepath.Join(mise, "downloads")},
	)
}
