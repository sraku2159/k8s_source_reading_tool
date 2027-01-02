package main

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

const day = 24 * time.Hour

// retentionFixture は、本物の保存先（ファイル）に置いた、使わなくなったバージョンのトレース。どれも3日前に使わなくなった。
type retentionFixture struct {
	workDir string
	traces  port.TraceStore
	// old は3日前に使わなくなったバージョンのトレース、linked はそのうちゴールに結んだもの、current は一番新しいバージョンのトレース。
	old, linked, current domain.TraceID
}

func newRetentionFixture(t *testing.T) retentionFixture {
	t.Helper()
	f := retentionFixture{workDir: t.TempDir()}
	env := Env{WorkDir: f.workDir}
	var err error
	if f.traces, err = traceStores.Select(env, nil); err != nil {
		t.Fatal(err)
	}
	f.old = f.record(t, 5*day, "aaa")
	f.linked = f.record(t, 4*day, "aaa")
	f.current = f.record(t, 3*day, "bbb")
	goals, err := goalStores.Select(env, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := goals.Create(t.Context(), domain.Goal{Title: "残す", Traces: []domain.TraceID{f.linked}}); err != nil {
		t.Fatal(err)
	}
	return f
}

// record は、ago だけ前に commit で記録して終えたトレースを作る。
func (f retentionFixture) record(t *testing.T, ago time.Duration, commit string) domain.TraceID {
	t.Helper()
	id, err := f.traces.Create(t.Context(), domain.TraceHeader{Source: domain.ResolvedSource{Commit: commit}, StartedAt: time.Now().Add(-ago)})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.traces.Finish(t.Context(), id, domain.TraceResult{}); err != nil {
		t.Fatal(err)
	}
	return id
}

func (f retentionFixture) ids(t *testing.T) []domain.TraceID {
	t.Helper()
	list, err := f.traces.List(t.Context(), domain.TraceFilter{})
	if err != nil {
		t.Fatal(err)
	}
	var out []domain.TraceID
	for _, s := range list {
		out = append(out, s.ID)
	}
	return out
}

func settingsClient(base string) uiv1connect.ToolSettingsServiceClient {
	return uiv1connect.NewToolSettingsServiceClient(http.DefaultClient, base+"/api")
}

func retentionOf(t *testing.T, c uiv1connect.ToolSettingsServiceClient) *uiv1.TraceRetentionSetting {
	t.Helper()
	res, err := c.GetToolSettings(t.Context(), connect.NewRequest(&uiv1.GetToolSettingsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.GetTraceRetention()
}

func expectRetention(t *testing.T, got *uiv1.TraceRetentionSetting, after time.Duration, source uiv1.TraceRetentionSource) {
	t.Helper()
	if got.GetAfter().AsDuration() != after || got.GetSource() != source {
		t.Errorf("trace retention = %v from %v, want %v from %v", got.GetAfter().AsDuration(), got.GetSource(), after, source)
	}
}

// 残す日数を短くすると、消えると確かめたトレースだけがすぐに消え、起動し直しても短いまま。ゴールに結んだトレースと、いま使っている
// バージョンのトレースは残る。
func TestChangeTraceRetentionFromTheSettingsPage(t *testing.T) {
	f := newRetentionFixture(t)
	c := settingsClient(startAppWith(t, options{workDir: f.workDir}))
	expectRetention(t, retentionOf(t, c), 7*day, uiv1.TraceRetentionSource_TRACE_RETENTION_SOURCE_DEFAULT)

	two := durationpb.New(2 * day)
	p, err := c.PreviewTraceRetention(t.Context(), connect.NewRequest(&uiv1.PreviewTraceRetentionRequest{After: two}))
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Msg.GetExpired(); len(got) != 1 || got[0].GetId() != string(f.old) || p.Msg.GetLinkedCount() != 1 || p.Msg.GetPendingCount() != 0 {
		t.Fatalf("preview = %v, want only %s to expire and 1 linked", p.Msg, f.old)
	}

	// 確かめていないトレースが消えるなら、何も変えない。
	set := func(after *durationpb.Duration, confirmed ...string) (*uiv1.SetTraceRetentionResponse, error) {
		res, err := c.SetTraceRetention(t.Context(), connect.NewRequest(&uiv1.SetTraceRetentionRequest{After: after, ConfirmedTraceIds: confirmed}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}
	if _, err := set(two); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("SetTraceRetention without the confirmation = %v, want aborted", err)
	}
	expectRetention(t, retentionOf(t, c), 7*day, uiv1.TraceRetentionSource_TRACE_RETENTION_SOURCE_DEFAULT)
	if got := f.ids(t); len(got) != 3 {
		t.Fatalf("traces after the refused change = %v, want all", got)
	}

	res, err := set(two, string(f.old))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.GetDeletedTraceIds(), []string{string(f.old)}) || len(res.GetFailed()) != 0 {
		t.Errorf("SetTraceRetention = %v, want %s deleted", res, f.old)
	}
	if got, want := f.ids(t), []domain.TraceID{f.current, f.linked}; !slices.Equal(got, want) {
		t.Errorf("traces after the change = %v, want %v", got, want)
	}

	restarted := settingsClient(startAppWith(t, options{workDir: f.workDir}))
	expectRetention(t, retentionOf(t, restarted), 2*day, uiv1.TraceRetentionSource_TRACE_RETENTION_SOURCE_SAVED)

	if _, err := set(nil); err != nil {
		t.Fatalf("back to the default: %v", err)
	}
	if got := retentionOf(t, c); got.GetSaved() != nil {
		t.Errorf("saved = %v after going back to the default, want none", got.GetSaved())
	}
	expectRetention(t, retentionOf(t, c), 7*day, uiv1.TraceRetentionSource_TRACE_RETENTION_SOURCE_DEFAULT)
}

// 読めないゴールがあるあいだは、消えるトレースを先に確かめられないので、短くできない。長くはできる。読めるようになってからバックエンドを
// 起動しても、確かめていないトレースは消えない。
func TestTraceRetentionCannotBeShortenedWhileAGoalIsUnreadable(t *testing.T) {
	f := newRetentionFixture(t)
	goals, err := filepath.Glob(filepath.Join(f.workDir, "goals", "*", "goal.json"))
	if err != nil || len(goals) != 1 {
		t.Fatalf("goal files = %v, %v, want one", goals, err)
	}
	good, err := os.ReadFile(goals[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(goals[0], []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := settingsClient(startAppWith(t, options{workDir: f.workDir}))
	set := func(after time.Duration) error {
		_, err := c.SetTraceRetention(t.Context(), connect.NewRequest(&uiv1.SetTraceRetentionRequest{After: durationpb.New(after)}))
		return err
	}
	if err := set(2 * day); connect.CodeOf(err) != connect.CodeAborted {
		t.Errorf("SetTraceRetention(2 days) = %v, want aborted", err)
	}
	if err := set(30 * day); err != nil {
		t.Errorf("SetTraceRetention(30 days) = %v, want it saved", err)
	}
	if err := os.WriteFile(goals[0], good, 0o600); err != nil {
		t.Fatal(err)
	}
	expectRetention(t, retentionOf(t, settingsClient(startAppWith(t, options{workDir: f.workDir}))), 30*day, uiv1.TraceRetentionSource_TRACE_RETENTION_SOURCE_SAVED)
	if got := f.ids(t); len(got) != 3 {
		t.Errorf("traces = %v, want all", got)
	}
}

func TestTraceRetentionRejectsWhatCannotBeSaved(t *testing.T) {
	c := settingsClient(startAppWith(t, options{workDir: t.TempDir()}))
	for name, after := range map[string]time.Duration{"zero": 0, "too short": day - time.Second, "too long": 3651 * day, "negative": -day} {
		t.Run(name, func(t *testing.T) {
			_, err := c.SetTraceRetention(t.Context(), connect.NewRequest(&uiv1.SetTraceRetentionRequest{After: durationpb.New(after)}))
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Errorf("SetTraceRetention(%v) = %v, want invalid_argument", after, err)
			}
		})
	}
}

// 起動オプションで指定した時間は、保存した時間より優先し、画面からは変えられない。
func TestTraceRetentionOptionWins(t *testing.T) {
	dir := t.TempDir()
	if err := saveRetention(dir, `{"version": 1, "traceRetention": "24h0m0s"}`); err != nil {
		t.Fatal(err)
	}
	c := settingsClient(startAppWith(t, options{workDir: dir, traceRetention: 90 * day}))
	got := retentionOf(t, c)
	expectRetention(t, got, 90*day, uiv1.TraceRetentionSource_TRACE_RETENTION_SOURCE_OPTION)
	if got.GetSaved().AsDuration() != day {
		t.Errorf("saved = %v, want 24h", got.GetSaved())
	}
	_, err := c.SetTraceRetention(t.Context(), connect.NewRequest(&uiv1.SetTraceRetentionRequest{After: durationpb.New(2 * day)}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("SetTraceRetention = %v, want failed_precondition", err)
	}
}

// 保存した時間を読めないときは、デフォルトに戻さず、いちばん長い時間で残す。保存し直すと直る。
func TestUnreadableTraceRetentionDeletesNothing(t *testing.T) {
	for name, data := range map[string]string{"broken": "{", "out of range": `{"version": 1, "traceRetention": "1s"}`} {
		t.Run(name, func(t *testing.T) {
			f := newRetentionFixture(t)
			if err := saveRetention(f.workDir, data); err != nil {
				t.Fatal(err)
			}
			c := settingsClient(startAppWith(t, options{workDir: f.workDir}))
			got := retentionOf(t, c)
			expectRetention(t, got, 3650*day, uiv1.TraceRetentionSource_TRACE_RETENTION_SOURCE_UNREADABLE)
			if got.GetProblem() == "" {
				t.Error("problem is empty, want the reason")
			}
			if ids := f.ids(t); len(ids) != 3 {
				t.Errorf("traces = %v, want all", ids)
			}
			if _, err := c.SetTraceRetention(t.Context(), connect.NewRequest(&uiv1.SetTraceRetentionRequest{After: durationpb.New(30 * day)})); err != nil {
				t.Fatal(err)
			}
			expectRetention(t, retentionOf(t, c), 30*day, uiv1.TraceRetentionSource_TRACE_RETENTION_SOURCE_SAVED)
		})
	}
}

func saveRetention(workDir, data string) error {
	return os.WriteFile(filepath.Join(workDir, "tool-settings.json"), []byte(data), 0o600)
}

// ほかのサイトを開いたブラウザからは、設定を変えられない。ブラウザは、ほかのサイトからの POST にそのサイトの Origin（sandbox の iframe
// などでは null）を付ける。
func TestOtherSitesCannotChangeTheSettings(t *testing.T) {
	base := startAppWith(t, options{workDir: t.TempDir()})
	for _, origin := range []string{"https://example.com", "http://localhost:3000", "null"} {
		t.Run(origin, func(t *testing.T) {
			req := connect.NewRequest(&uiv1.SetTraceRetentionRequest{After: durationpb.New(day)})
			req.Header().Set("Origin", origin)
			if _, err := settingsClient(base).SetTraceRetention(t.Context(), req); connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Errorf("SetTraceRetention from %s = %v, want permission_denied", origin, err)
			}
		})
	}
	expectRetention(t, retentionOf(t, settingsClient(base)), 7*day, uiv1.TraceRetentionSource_TRACE_RETENTION_SOURCE_DEFAULT)
}

func numbersOf(t *testing.T, c uiv1connect.ToolSettingsServiceClient) (map[uiv1.NumberSettingId]*uiv1.NumberSetting, string) {
	t.Helper()
	res, err := c.GetToolSettings(t.Context(), connect.NewRequest(&uiv1.GetToolSettingsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	out := map[uiv1.NumberSettingId]*uiv1.NumberSetting{}
	for _, n := range res.Msg.GetNumbers() {
		out[n.GetId()] = n
	}
	return out, res.Msg.GetNumbersProblem()
}

// setNumber は、id の値を value に変える。value が負なら、デフォルトに戻す。
func setNumber(t *testing.T, c uiv1connect.ToolSettingsServiceClient, id uiv1.NumberSettingId, value int32) error {
	t.Helper()
	req := &uiv1.SetNumberSettingRequest{Id: id}
	if value >= 0 {
		req.Value = &value
	}
	_, err := c.SetNumberSetting(t.Context(), connect.NewRequest(req))
	return err
}

// 整数の設定は、どれも保存でき、起動し直しても残り、デフォルトに戻せる。ほかの設定は変わらない。
func TestChangeNumbersFromTheSettingsPage(t *testing.T) {
	dir := t.TempDir()
	if err := saveRetention(dir, `{"version": 1, "traceRetention": "72h0m0s"}`); err != nil {
		t.Fatal(err)
	}
	c := settingsClient(startAppWith(t, options{workDir: dir}))
	defaults := map[uiv1.NumberSettingId]int32{
		uiv1.NumberSettingId_NUMBER_SETTING_ID_QUIET_PERIOD:     10,
		uiv1.NumberSettingId_NUMBER_SETTING_ID_MAX_DURATION:     2,
		uiv1.NumberSettingId_NUMBER_SETTING_ID_CAPTURE_BUDGET:   2,
		uiv1.NumberSettingId_NUMBER_SETTING_ID_CAPTURE_LIMIT:    3,
		uiv1.NumberSettingId_NUMBER_SETTING_ID_OVERHEAD_RUNS:    15,
		uiv1.NumberSettingId_NUMBER_SETTING_ID_RELEASE_INTERVAL: 24,
		uiv1.NumberSettingId_NUMBER_SETTING_ID_RESTART_LIMIT:    3,
	}
	before, problem := numbersOf(t, c)
	if len(before) != len(defaults) || problem != "" {
		t.Fatalf("numbers = %v with the problem %q, want %d of them", before, problem, len(defaults))
	}
	for id, want := range defaults {
		if n := before[id]; n.GetValue() != want || n.GetDefaultValue() != want || n.GetSaved() {
			t.Errorf("%v = %v, want the default %d", id, n, want)
		}
		if err := setNumber(t, c, id, before[id].GetMax()); err != nil {
			t.Errorf("save the largest %v: %v", id, err)
		}
		if err := setNumber(t, c, id, before[id].GetMax()+1); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("save %v over the range = %v, want invalid_argument", id, err)
		}
	}
	if err := setNumber(t, c, uiv1.NumberSettingId_NUMBER_SETTING_ID_UNSPECIFIED, 1); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("save without an id = %v, want invalid_argument", err)
	}

	restarted := settingsClient(startAppWith(t, options{workDir: dir}))
	after, _ := numbersOf(t, restarted)
	for id := range defaults {
		if got := after[id]; got.GetValue() != got.GetMax() || !got.GetSaved() {
			t.Errorf("%v after the restart = %v, want the saved maximum", id, got)
		}
		if err := setNumber(t, restarted, id, -1); err != nil {
			t.Errorf("reset %v: %v", id, err)
		}
	}
	reset, _ := numbersOf(t, restarted)
	for id, want := range defaults {
		if got := reset[id]; got.GetValue() != want || got.GetSaved() {
			t.Errorf("%v after the reset = %v, want the default %d", id, got, want)
		}
	}
	expectRetention(t, retentionOf(t, restarted), 3*day, uiv1.TraceRetentionSource_TRACE_RETENTION_SOURCE_SAVED)
}

// 詳しく記録する関数を足すときの回数は、変えるとすぐに、初めの値として使われる。足した関数の回数は変わらない。
func TestCaptureLimitSettingIsTheDefaultOfNewFunctions(t *testing.T) {
	base := startAppWith(t, options{workDir: t.TempDir()})
	settings, detailed := settingsClient(base), uiv1connect.NewDetailedFunctionServiceClient(http.DefaultClient, base+"/api")
	add := func(function string) {
		t.Helper()
		fn := &uiv1.DetailedFunction{Component: "kube-apiserver", Function: function}
		if _, err := detailed.SetDetailedFunction(t.Context(), connect.NewRequest(&uiv1.SetDetailedFunctionRequest{Function: fn})); err != nil {
			t.Fatal(err)
		}
	}
	add("main.before")
	if err := setNumber(t, settings, uiv1.NumberSettingId_NUMBER_SETTING_ID_CAPTURE_LIMIT, 7); err != nil {
		t.Fatal(err)
	}
	add("main.after")
	res, err := detailed.ListDetailedFunctions(t.Context(), connect.NewRequest(&uiv1.ListDetailedFunctionsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int32{}
	for _, f := range res.Msg.GetFunctions() {
		got[f.GetFunction()] = f.GetLimit()
	}
	if res.Msg.GetDefaultLimit() != 7 || got["main.before"] != 3 || got["main.after"] != 7 {
		t.Errorf("default = %d, functions = %v, want 7, before 3 and after 7", res.Msg.GetDefaultLimit(), got)
	}
}

// 保存した設定を読めないあいだは、デフォルトを使い、ほかの設定を消さないように、変えるのを断る。日数を保存し直すと、変えられる。
func TestNumbersCannotBeSavedOverAnUnreadableFile(t *testing.T) {
	dir := t.TempDir()
	if err := saveRetention(dir, "{"); err != nil {
		t.Fatal(err)
	}
	c := settingsClient(startAppWith(t, options{workDir: dir}))
	const id = uiv1.NumberSettingId_NUMBER_SETTING_ID_QUIET_PERIOD
	if numbers, problem := numbersOf(t, c); problem == "" || numbers[id].GetValue() != 10 {
		t.Errorf("quiet period = %v with the problem %q, want the default and the reason", numbers[id], problem)
	}
	if err := setNumber(t, c, id, 30); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("SetNumberSetting = %v, want failed_precondition", err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "tool-settings.json")); err != nil || string(data) != "{" {
		t.Errorf("the file = %q, %v, want it unchanged", data, err)
	}
	if _, err := c.SetTraceRetention(t.Context(), connect.NewRequest(&uiv1.SetTraceRetentionRequest{After: durationpb.New(30 * day)})); err != nil {
		t.Fatal(err)
	}
	if err := setNumber(t, c, id, 30); err != nil {
		t.Errorf("SetNumberSetting after the file is readable: %v", err)
	}
	expectRetention(t, retentionOf(t, settingsClient(startAppWith(t, options{workDir: dir}))), 30*day, uiv1.TraceRetentionSource_TRACE_RETENTION_SOURCE_SAVED)
}
