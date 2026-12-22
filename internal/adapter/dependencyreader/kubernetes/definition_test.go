package kubernetes_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/dependencyreader/kubernetes"
)

func TestLoadFilesRejectsInvalidFiles(t *testing.T) {
	for name, b := range map[string]string{
		"empty":                "files: []\n",
		"unknown field":        "files:\n  - {path: a, format: dependencies-yaml, command: ls}\n",
		"unknown format":       "files:\n  - {path: a, format: shell}\n",
		"outside the source":   "files:\n  - {path: ../a, format: dependencies-yaml}\n",
		"no path":              "files:\n  - {format: dependencies-yaml}\n",
		"line without a name":  "files:\n  - {path: a, format: line, pattern: '(.)'}\n",
		"line without pattern": "files:\n  - {path: a, format: line, name: etcd}\n",
		"yaml with a pattern":  "files:\n  - {path: a, format: dependencies-yaml, pattern: '(.)'}\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := kubernetes.LoadFiles([]byte(b)); err == nil {
				t.Error("LoadFiles returned no error")
			}
		})
	}
}
