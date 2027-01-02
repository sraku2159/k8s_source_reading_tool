package gitrepo

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 行は、git 2.43 で github.com/kubernetes/kubernetes を取り込んだときの標準エラー出力。
func TestParseFetchLine(t *testing.T) {
	for _, c := range []struct {
		text        string
		overwritten bool
		want        domain.CommandOutput
		ok          bool
	}{
		{"remote: Enumerating objects: 1856651, done.        ", false, domain.CommandOutput{Text: "remote: Enumerating objects: 1856651, done.", Phase: domain.PhasePreparing}, true},
		{"remote: Counting objects:  45% (57/125)        ", true, domain.CommandOutput{Text: "remote: Counting objects:  45% (57/125)", Transient: true, Phase: domain.PhasePreparing, Percent: new(45)}, true},
		{"Receiving objects:  44% (816927/1856651), 708.43 MiB | 38.84 MiB/s", true, domain.CommandOutput{Text: "Receiving objects:  44% (816927/1856651), 708.43 MiB | 38.84 MiB/s", Transient: true, Phase: domain.PhaseReceiving, Percent: new(44)}, true},
		{"Resolving deltas: 100% (1359059/1359059), done.", false, domain.CommandOutput{Text: "Resolving deltas: 100% (1359059/1359059), done.", Phase: domain.PhaseResolving, Percent: new(100)}, true},
		{"fatal: early EOF", false, domain.CommandOutput{Text: "fatal: early EOF"}, true},
		{" ! [rejected]        v1.9.9     -> v1.9.9  (would clobber existing tag)", false, domain.CommandOutput{Text: " ! [rejected]        v1.9.9     -> v1.9.9  (would clobber existing tag)"}, true},
		{"From https://github.com/kubernetes/kubernetes", false, domain.CommandOutput{}, false},
		{" * [new tag]                 v1.9.9                   -> v1.9.9", false, domain.CommandOutput{}, false},
		{"", false, domain.CommandOutput{}, false},
	} {
		got, ok := parseFetchLine(c.text, c.overwritten)
		if !reflect.DeepEqual(got, c.want) || ok != c.ok {
			t.Errorf("parseFetchLine(%q, %v) = %+v, %v; want %+v, %v", c.text, c.overwritten, got, ok, c.want, c.ok)
		}
	}
}

func TestLineWriterSplitsAcrossWrites(t *testing.T) {
	type line struct {
		text        string
		overwritten bool
	}
	var got []line
	w := &lineWriter{line: func(s string, o bool) { got = append(got, line{s, o}) }}
	for _, s := range []string{"a 1", "%\ra 2%\r", "a, done.\nssh: x\r", "\nssh: y\r\nlast"} {
		if n, err := w.Write([]byte(s)); n != len(s) || err != nil {
			t.Fatalf("Write(%q) = %d, %v", s, n, err)
		}
	}
	w.flush()
	if want := []line{{"a 1%", true}, {"a 2%", true}, {"a, done.", false}, {"ssh: x", false}, {"ssh: y", false}, {"last", false}}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// 本物の git のサーバー（git http-backend）が、pack を半分送ったところで送信をやめたら、取り込みは失敗になり、その理由がエラーに入る。
// 途中で終わった取り込みが残した pack は消し、ほかの処理がまだ書いている可能性のある pack は残す。
func TestFetchFailsWhenTheServerGoesSilent(t *testing.T) {
	root := t.TempDir()
	// オブジェクトを 100 個（fetch.unpackLimit のデフォルト）より多くして、git が pack のまま保存するようにする。圧縮しても小さくならない
	// ように、ファイルの中身は乱数にする。
	content := make([]byte, 10_000)
	for i := range 120 {
		if _, err := rand.Read(content); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, fmt.Sprint(i)), content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "c"}} {
		if _, err := Git(t.Context(), root, args...); err != nil {
			t.Fatal(err)
		}
	}
	execPath, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{
		Path: filepath.Join(strings.TrimSpace(string(execPath)), "git-http-backend"),
		Env:  []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"},
	}
	released := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		backend.ServeHTTP(rec, r)
		body := rec.Body.Bytes()
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		if !bytes.Contains(body, []byte("PACK")) {
			_, _ = w.Write(body)
			return
		}
		_, _ = w.Write(body[:len(body)/2])
		w.(http.Flusher).Flush()
		<-released
	}))
	defer srv.Close()
	defer close(released)

	dir := filepath.Join(t.TempDir(), "clone.git")
	if err := InitBare(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	pack := filepath.Join(dir, "objects", "pack")
	for name, age := range map[string]time.Duration{"tmp_pack_old": time.Hour, "tmp_pack_gc": time.Minute} {
		if err := os.WriteFile(filepath.Join(pack, name), nil, 0o444); err != nil {
			t.Fatal(err)
		}
		if at := time.Now().Add(-age); os.Chtimes(filepath.Join(pack, name), at, at) != nil {
			t.Fatal("set the time of " + name)
		}
	}
	var phases []domain.CommandPhase
	err = fetch(t.Context(), dir, srv.URL+"/.git", 0, 2*time.Second, func(o domain.CommandOutput) { phases = append(phases, o.Phase) }, "+refs/heads/*:refs/heads/*")
	if !IsGitError(err) || !strings.Contains(err.Error(), "Operation too slow") {
		t.Fatalf("fetch from a silent server = %v, want the error of a stalled transfer", err)
	}
	if strings.Contains(err.Error(), "objects:") {
		t.Errorf("error %q contains the progress", err)
	}
	if len(phases) == 0 || phases[0] != domain.PhasePreparing {
		t.Errorf("phases = %v, want the progress of the remote repository first", phases)
	}
	if left, err := filepath.Glob(filepath.Join(pack, "*")); err != nil || len(left) != 1 || filepath.Base(left[0]) != "tmp_pack_gc" {
		t.Errorf("files in the clone = %v, %v; want only the one which may still be written", left, err)
	}
}
