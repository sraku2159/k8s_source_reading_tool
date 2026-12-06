package usecase

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 偽の実装を組み合わせたユースケースのテストは internal/usecasetest にある。
// ここでは、port の実装に頼らない部分だけを確かめる。

func TestNewClusterRejectsIncompleteConfig(t *testing.T) {
	_, err := NewCluster(ClusterConfig{WorkDir: "/tmp/kaidoku"})
	if err == nil {
		t.Fatal("NewCluster accepted a config without ports")
	}
	for _, name := range []string{"Fetcher", "Catalog", "SourceCatalog", "Builds", "Processes", "Data", "Events", "Builders"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name the missing %s", err, name)
		}
	}
	if _, err := NewProvisioner(ProvisionerConfig{}); err == nil {
		t.Error("NewProvisioner accepted a config without Environment")
	}
}

func TestSourceDirStaysInsideWorkDir(t *testing.T) {
	c := &Cluster{workDir: "/work"}
	got, err := c.sourceDir("etcd", "0123abcd")
	if err != nil || got != filepath.Join("/work", "source", "etcd", "0123abcd") {
		t.Errorf("sourceDir = %q, %v", got, err)
	}
	for _, bad := range []string{"", ".", "..", "../etc", "a/b", `a\b`, "a\x00b"} {
		if got, err := c.sourceDir("etcd", bad); err == nil {
			t.Errorf("sourceDir(etcd, %q) = %q, want an error", bad, got)
		}
		if got, err := c.sourceDir(domain.SourceName(bad), "0123abcd"); err == nil {
			t.Errorf("sourceDir(%q, 0123abcd) = %q, want an error", bad, got)
		}
	}
}

func TestTailBufferKeepsTheEnd(t *testing.T) {
	b := &tailBuffer{limit: 5}
	for _, s := range []string{"abc", "defg", "h"} {
		if n, err := b.Write([]byte(s)); n != len(s) || err != nil {
			t.Fatalf("Write(%q) = %d, %v", s, n, err)
		}
	}
	if got := b.String(); got != "defgh" {
		t.Errorf("String = %q, want %q", got, "defgh")
	}
}
