package process_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

var dataWriter = domain.DataWriter{Source: "etcd", Ref: "v3.6.8", Commit: "ccc", Time: time.Date(2026, 12, 22, 6, 0, 0, 0, time.UTC)}

// writeData は、コンポーネント good のデータのディレクトリに、起動しないでファイルを置く。
func writeData(t *testing.T, dir string) {
	t.Helper()
	data := filepath.Join(dir, string(good), "data")
	must(t, os.MkdirAll(data, 0o700), "MkdirAll")
	must(t, os.WriteFile(filepath.Join(data, "marker"), nil, 0o600), "WriteFile")
}

func expectHistory(t *testing.T, r *process.Runtime, want domain.DataHistory) {
	t.Helper()
	got, err := r.DataHistory(testContext(t), good)
	must(t, err, "DataHistory")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DataHistory = %+v, want %+v", got, want)
	}
}

// 記録はデータの隣に残り、エージェントを起動し直しても（同じディレクトリで New し直しても）読める。
func TestDataVersionsSurviveARestartOfTheAgent(t *testing.T) {
	dir := t.TempDir()
	r := newRuntime(t, process.Config{Dir: dir}, definition(t, good))
	must(t, r.RecordDataWriter(testContext(t), good, dataWriter), "RecordDataWriter")
	writeData(t, dir)

	again := newRuntime(t, process.Config{Dir: dir}, definition(t, good))
	expectHistory(t, again, domain.DataHistory{Present: true, Writers: []domain.DataWriter{dataWriter}})

	must(t, again.ResetData(testContext(t), good), "ResetData")
	if _, err := os.Stat(filepath.Join(dir, string(good), "data-versions.json")); !os.IsNotExist(err) {
		t.Errorf("record after ResetData: %v, want removed", err)
	}
}

// 壊れた記録では起動を止めず、書いたバージョンが分からないデータとして扱う。
func TestBrokenDataVersionsAreUnknown(t *testing.T) {
	dir := t.TempDir()
	r := newRuntime(t, process.Config{Dir: dir}, definition(t, good))
	writeData(t, dir)
	must(t, os.WriteFile(filepath.Join(dir, string(good), "data-versions.json"), []byte("{"), 0o600), "WriteFile")
	expectHistory(t, r, domain.DataHistory{Present: true, Incomplete: true})
	must(t, r.RecordDataWriter(testContext(t), good, dataWriter), "RecordDataWriter")
	expectHistory(t, r, domain.DataHistory{Present: true, Incomplete: true, Writers: []domain.DataWriter{dataWriter}})
}

// 起動の引数に {{data}} のないコンポーネントは、データを持たないので何も残さない。
func TestComponentWithoutDataKeepsNoVersions(t *testing.T) {
	dir := t.TempDir()
	def := definition(t, good)
	def.Args = []string{"--listen=127.0.0.1:0"}
	r := newRuntime(t, process.Config{Dir: dir}, def)
	writeData(t, dir)
	must(t, r.RecordDataWriter(testContext(t), good, dataWriter), "RecordDataWriter")
	expectHistory(t, r, domain.DataHistory{})
	if _, err := os.Stat(filepath.Join(dir, string(good), "data-versions.json")); !os.IsNotExist(err) {
		t.Errorf("record of a component without data: %v, want none", err)
	}
}
