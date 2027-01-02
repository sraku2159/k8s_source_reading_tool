package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"

	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// testGitHubToken は、本物ではないトークン。応答、ログ、ファイルに出ていないかを探すのに使う。
const testGitHubToken = "ghp_kaidokuTestTokenDoNotLeak"

// gitHubServer は、GitHub の代わりに答える手元のサーバー。accept のトークンだけを受け付け、断るときは、受け取ったトークンを応答に入れる
// （エラーの文に移らないことを確かめるため）。
func gitHubServer(t *testing.T, accept string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "bearer "+accept {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, "bad credentials: "+got)
			return
		}
		w.Header().Set("X-OAuth-Scopes", "repo, read:org")
		json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
			"viewer": map[string]string{"login": "reader"}, "kubernetes": map[string]string{"id": "1"}, "enhancements": map[string]string{"id": "2"},
		}})
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// syncBuffer は、同時に書かれるログを溜める。
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func gitHubTokenOf(t *testing.T, c uiv1connect.ToolSettingsServiceClient) *uiv1.GitHubTokenSetting {
	t.Helper()
	res, err := c.GetToolSettings(t.Context(), connect.NewRequest(&uiv1.GetToolSettingsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.GetGithubToken()
}

func expectTokenSource(t *testing.T, got *uiv1.GitHubTokenSetting, want uiv1.GitHubTokenSource) {
	t.Helper()
	if got.GetSource() != want {
		t.Errorf("token source = %v, want %v", got.GetSource(), want)
	}
}

func setToken(c uiv1connect.ToolSettingsServiceClient, token string) error {
	_, err := c.SetGitHubToken(context.Background(), connect.NewRequest(&uiv1.SetGitHubTokenRequest{Token: token}))
	return err
}

// 画面でトークンを保存すると、起動し直さずに使い始め、起動し直しても残り、消すと使うのをやめる。
func TestSaveGitHubToken(t *testing.T) {
	t.Setenv(GitHubTokenEnv, "")
	opts := options{workDir: t.TempDir(), secretDir: filepath.Join(t.TempDir(), "secrets"), gitHubEndpoint: gitHubServer(t, testGitHubToken)}
	c := settingsClient(startAppWith(t, opts))
	expectTokenSource(t, gitHubTokenOf(t, c), uiv1.GitHubTokenSource_GIT_HUB_TOKEN_SOURCE_MISSING)
	check := func(c uiv1connect.ToolSettingsServiceClient) (*uiv1.CheckGitHubTokenResponse, error) {
		res, err := c.CheckGitHubToken(t.Context(), connect.NewRequest(&uiv1.CheckGitHubTokenRequest{}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}
	if _, err := check(c); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("CheckGitHubToken without a token = %v, want failed_precondition", err)
	}

	if err := setToken(c, " "+testGitHubToken+"\n"); err != nil {
		t.Fatal(err)
	}
	saved := gitHubTokenOf(t, c)
	expectTokenSource(t, saved, uiv1.GitHubTokenSource_GIT_HUB_TOKEN_SOURCE_SAVED)
	if saved.GetSavedAt() == nil {
		t.Error("saved_at is missing")
	}
	got, err := check(c)
	if err != nil || got.GetRejected() || got.GetLogin() != "reader" || !slices.Equal(got.GetScopes(), []string{"repo", "read:org"}) {
		t.Errorf("CheckGitHubToken = %v, %v, want reader with repo and read:org", got, err)
	}

	// GitHub につながらなければ、受け付けられなかったのとは分けて知らせる。
	offline := opts
	offline.gitHubEndpoint = "http://127.0.0.1:1"
	got, err = check(settingsClient(startAppWith(t, offline)))
	if err != nil || got.GetRejected() || got.GetProblem() == "" {
		t.Errorf("CheckGitHubToken without GitHub = %v, %v, want a problem", got, err)
	}

	restarted := settingsClient(startAppWith(t, opts))
	expectTokenSource(t, gitHubTokenOf(t, restarted), uiv1.GitHubTokenSource_GIT_HUB_TOKEN_SOURCE_SAVED)
	if _, err := restarted.DeleteGitHubToken(t.Context(), connect.NewRequest(&uiv1.DeleteGitHubTokenRequest{})); err != nil {
		t.Fatal(err)
	}
	expectTokenSource(t, gitHubTokenOf(t, restarted), uiv1.GitHubTokenSource_GIT_HUB_TOKEN_SOURCE_MISSING)
	if files, err := os.ReadDir(opts.secretDir); err != nil || len(files) != 0 {
		t.Errorf("files left after the deletion = %v, %v, want none", files, err)
	}
}

// トークンの値は、応答、エラー、ログ、作業用のディレクトリ（ほかのコンテナからも読める共有ボリューム）のどこにも出ない。残すファイルは
// 所有者だけが読める。
func TestGitHubTokenDoesNotLeak(t *testing.T) {
	t.Setenv(GitHubTokenEnv, "")
	opts := options{workDir: t.TempDir(), secretDir: filepath.Join(t.TempDir(), "secrets"), gitHubEndpoint: gitHubServer(t, "another")}
	var log syncBuffer
	base := startAppWithLog(t, opts, slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))

	var seen strings.Builder
	call := func(method, body string) {
		res, err := http.Post(base+"/api/kaidoku.ui.v1.ToolSettingsService/"+method, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		seen.WriteString(method + ": " + res.Status + " " + string(data) + "\n")
	}
	call("SetGitHubToken", `{"token":"`+testGitHubToken+` with spaces"}`)
	call("SetGitHubToken", `{"token":"`+testGitHubToken+`", "unknown": 1}`)
	call("SetGitHubToken", `{"token":"`+testGitHubToken+`"`)
	call("SetGitHubToken", `{"token":"`+testGitHubToken+`"}`)
	call("GetToolSettings", `{}`)
	call("CheckGitHubToken", `{}`)
	if !strings.Contains(seen.String(), `"rejected":true`) {
		t.Errorf("responses do not tell that GitHub rejected the token:\n%s", seen.String())
	}
	if strings.Contains(seen.String(), testGitHubToken) {
		t.Errorf("a response has the token:\n%s", seen.String())
	}
	if strings.Contains(log.String(), testGitHubToken) {
		t.Errorf("the log has the token:\n%s", log.String())
	}
	if got := filesWith(t, opts.workDir, testGitHubToken); len(got) != 0 {
		t.Errorf("files in the shared work directory with the token = %v, want none", got)
	}
	files := filesWith(t, opts.secretDir, testGitHubToken)
	if len(files) != 1 {
		t.Fatalf("files with the token = %v, want one", files)
	}
	for path, want := range map[string]fs.FileMode{files[0]: 0o600, opts.secretDir: 0o700} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("mode of %s = %v, want %v", path, got, want)
		}
	}
}

// 環境変数のトークンは、画面で保存したものより優先し、画面からは入れ替えられない。起動したあとの子プロセスには渡らない。
func TestGitHubTokenFromEnvironmentWinsAndIsNotInherited(t *testing.T) {
	opts := options{workDir: t.TempDir(), secretDir: filepath.Join(t.TempDir(), "secrets"), gitHubEndpoint: gitHubServer(t, testGitHubToken)}
	t.Setenv(GitHubTokenEnv, "")
	if err := setToken(settingsClient(startAppWith(t, opts)), "saved-before"); err != nil {
		t.Fatal(err)
	}

	t.Setenv(GitHubTokenEnv, testGitHubToken)
	c := settingsClient(startAppWith(t, opts))
	got := gitHubTokenOf(t, c)
	expectTokenSource(t, got, uiv1.GitHubTokenSource_GIT_HUB_TOKEN_SOURCE_ENV)
	if got.GetSavedAt() == nil {
		t.Error("saved_at is missing, want the time of the saved token which is not used")
	}
	if res, err := c.CheckGitHubToken(t.Context(), connect.NewRequest(&uiv1.CheckGitHubTokenRequest{})); err != nil || res.Msg.GetLogin() != "reader" {
		t.Errorf("CheckGitHubToken = %v, %v, want the token of the environment accepted", res, err)
	}
	if err := setToken(c, "other"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("SetGitHubToken = %v, want failed_precondition", err)
	}
	env, err := exec.CommandContext(t.Context(), "env").Output()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(env, []byte(testGitHubToken)) {
		t.Error("a child process inherits the token")
	}
	if _, err := c.DeleteGitHubToken(t.Context(), connect.NewRequest(&uiv1.DeleteGitHubTokenRequest{})); err != nil {
		t.Errorf("delete the saved token: %v", err)
	}
	expectTokenSource(t, gitHubTokenOf(t, c), uiv1.GitHubTokenSource_GIT_HUB_TOKEN_SOURCE_ENV)
}

// 保存したトークンのファイルがおかしくても起動でき、理由が画面に出て、保存し直すと直る。
func TestUnreadableGitHubToken(t *testing.T) {
	t.Setenv(GitHubTokenEnv, "")
	for name, data := range map[string]string{"empty": "", "not a token": testGitHubToken + " broken\nlines"} {
		t.Run(name, func(t *testing.T) {
			opts := options{workDir: t.TempDir(), secretDir: t.TempDir()}
			if err := os.WriteFile(filepath.Join(opts.secretDir, "github-token"), []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			c := settingsClient(startAppWith(t, opts))
			got := gitHubTokenOf(t, c)
			expectTokenSource(t, got, uiv1.GitHubTokenSource_GIT_HUB_TOKEN_SOURCE_MISSING)
			if got.GetProblem() == "" || strings.Contains(got.GetProblem(), testGitHubToken) {
				t.Errorf("problem = %q, want the reason without the token", got.GetProblem())
			}
			if err := setToken(c, testGitHubToken); err != nil {
				t.Fatal(err)
			}
			if got := gitHubTokenOf(t, c); got.GetProblem() != "" || got.GetSource() != uiv1.GitHubTokenSource_GIT_HUB_TOKEN_SOURCE_SAVED {
				t.Errorf("after saving again = %v, want it saved without a problem", got)
			}
		})
	}
}

// filesWith は、dir の下のファイルのうち、text を含むものを返す。
func filesWith(t *testing.T, dir, text string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(path)
		if err == nil && bytes.Contains(data, []byte(text)) {
			out = append(out, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
