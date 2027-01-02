// Package httpapi は、UI のための API（api/ui/v1 の ClusterService と EventService を Connect で）と、
// ビルドした UI の配信を行う。API は /api/ の下に置く（UI の生成したクライアントの baseUrl は /api）。
// イベントの配信は eventpublisher/eventrpc の Publisher を EventService として置く。
//
// UI と API は localhost だけで待ち受け、Host と Origin のヘッダーを検査する（guard.go）。
package httpapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/connecterr"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commonproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	commonv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/common/v1"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
	"github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1/uiv1connect"
)

// Cluster は、API が使うクラスタの操作。usecase.Cluster が満たす。
type Cluster interface {
	Start(ctx context.Context, spec domain.StartSpec) ([]domain.PreparedSource, error)
	Stop(ctx context.Context) error
	ResetData(ctx context.Context) error
	Status(ctx context.Context) ([]usecase.ComponentStateEvent, error)
	Sources() []usecase.ComponentSource
	LastStarted() usecase.LastStart
	NotRestored() []usecase.RestoreProblem
	// Restarting は、利用者の操作ではなく、自分で終わったコンポーネントをバックエンドが起動し直している途中かを返す。
	Restarting() bool
	Rebuild(ctx context.Context, name domain.ComponentName, settings domain.Settings) (domain.Process, error)
	RebuildEdited(ctx context.Context, name domain.ComponentName, settings domain.Settings, edit domain.EditVersionID) (domain.Process, error)
}

// SettingsView は、コンポーネントの設定値と feature gate の一覧（usecase.ComponentSettingsView）。
type SettingsView interface {
	Get(ctx context.Context, name domain.ComponentName) (usecase.ComponentSettingsReport, error)
}

var _ SettingsView = (*usecase.ComponentSettingsView)(nil)

var _ Cluster = (*usecase.Cluster)(nil)

// APIPrefix は、API を置くパスの頭。
const APIPrefix = "/api"

// maxRequestBytes は、API のリクエストの本文の上限。
const maxRequestBytes = 1 << 20

// Config は Server を組み立てる入力。機能ごとの構造体に分け、項目はその機能のサービスのファイルに置く。
type Config struct {
	// Cluster は、クラスタの起動と停止、全体図、コンポーネントの詳細ページ。
	Cluster ClusterConfig
	// Objects は、オブジェクトの送信。
	Objects ObjectConfig
	// Recording は、トレースとその記録、記録するものの指定。
	Recording RecordingConfig
	// Snapshots は、スナップショット。
	Snapshots SnapshotConfig
	// Breakpoints は、ブレークポイントの操作。nil なら一覧は空、ほかは failed_precondition を返す。
	Breakpoints Breakpoints
	// Sources は、ソースコードの閲覧と書き換え。
	Sources SourceConfig
	// Goals は、ゴール。
	Goals GoalConfig
	// Features は、選んだ参照先で使える機能と、バージョンの組み合わせ、外の定義。
	Features FeatureConfig
	// Releases は、正式リリースの一覧。nil なら failed_precondition を返す。
	Releases Releases
	// Disk は、ディスクの使用量の一覧と、ビルドの前の空きの見込み。nil なら failed_precondition を返す。
	Disk Disk
	// ToolSettings は、ツール全体の設定。
	ToolSettings ToolSettingsConfig
	// Events は、イベントの配信。
	Events EventConfig
	// UI はビルドした UI のファイル。index.html がなければ、UI を開いたときにビルドが要ることを知らせる。
	UI fs.FS
	// Port は待ち受けているポート。Host と Origin の検査に使う。
	Port string
	// Context は、起動、停止、データの初期化のように長くかかる操作の寿命。リクエストが終わっても続けるため、
	// リクエストの ctx は使わない。終わったら進行中の操作も止める。
	Context context.Context
	Logger  *slog.Logger
}

// check は、要る項目が欠けていればエラーを返す。nil でよい項目は、その機能を使えないだけなので確かめない。
func (c Config) check() error {
	if err := cmp.Or(c.Cluster.check(), c.Objects.check(), c.Recording.check(), c.Events.check()); err != nil {
		return err
	}
	switch {
	case c.UI == nil:
		return errors.New("httpapi: UI is required")
	case c.Port == "":
		return errors.New("httpapi: Port is required")
	case c.Context == nil:
		return errors.New("httpapi: Context is required")
	}
	return nil
}

// ClusterConfig は、クラスタの起動と停止、全体図、コンポーネントの詳細ページ（ClusterService）に使うもの。
type ClusterConfig struct {
	// Operations は、クラスタの操作。
	Operations Cluster
	// Components は、全体図に描くコンポーネントの定義。
	Components port.ComponentCatalog
	// SourceCatalog は、ソースの定義。起動の画面に、指定しなければ使うバージョンを出す。nil なら出さない。
	SourceCatalog port.SourceCatalog
	// StartPreviews は、起動すると何が起きるかの見込みを返す。nil なら failed_precondition を返す。
	StartPreviews StartPreviews
	// Settings は、詳細ページに並べる設定値と feature gate。
	Settings SettingsView
	// Logs は、詳細ページのログ（ビルドのログと実行のログ）。
	Logs port.LogSource
	// LogHeartbeat は、ログのストリームで空の応答を送る間隔。0 なら DefaultLogHeartbeat。
	LogHeartbeat time.Duration
	// OperationLog は、クラスタの操作のいまの手順とログ。Operations に渡した OperationLog と同じものを渡す。nil なら新しく作り、操作の
	// 始まり、終わり、失敗だけを記録する。
	OperationLog *usecase.OperationLog
}

func (c ClusterConfig) check() error {
	switch {
	case c.Operations == nil:
		return errors.New("httpapi: Cluster.Operations is required")
	case c.Components == nil:
		return errors.New("httpapi: Cluster.Components is required")
	case c.Settings == nil:
		return errors.New("httpapi: Cluster.Settings is required")
	case c.Logs == nil:
		return errors.New("httpapi: Cluster.Logs is required")
	}
	return nil
}

// EventConfig は、イベントの配信（EventService）に使うもの。
type EventConfig struct {
	// Handler は EventService の実装（eventpublisher/eventrpc の Publisher）。
	Handler uiv1connect.EventServiceHandler
	// Publisher は、操作が失敗したときの結果を cluster-progress のイベントで UI に届ける先。
	// 手順に入る前の失敗（指定のエラーなど）は、手順の進み具合としては配信されないので、ここで補う。
	Publisher port.EventPublisher
}

func (c EventConfig) check() error {
	switch {
	case c.Handler == nil:
		return errors.New("httpapi: Events.Handler is required")
	case c.Publisher == nil:
		return errors.New("httpapi: Events.Publisher is required")
	}
	return nil
}

// Server は API と UI を配信する。API の ClusterService を実装する。
type Server struct {
	cluster ClusterConfig
	// recording は、起動と再ビルドを最初から記録するときに使う。nil なら記録できない。
	recording Recording
	// edits は、書き換えたバージョンを重ねる再ビルドを受けるかを決める。nil なら受けない。
	edits     SourceEdits
	publisher port.EventPublisher
	files     fs.FS
	port      string
	// ctx は、裏で続ける操作の寿命（Config.Context）。
	ctx context.Context
	log *slog.Logger
	mux *http.ServeMux
	// op は、画面から始めた、進行中のクラスタの操作の名前。なければ nil。
	op      atomic.Pointer[string]
	pending sync.WaitGroup
}

var _ uiv1connect.ClusterServiceHandler = (*Server)(nil)

// New は Server を返す。
func New(cfg Config) (*Server, error) {
	if err := cfg.check(); err != nil {
		return nil, err
	}
	s := &Server{
		cluster: cfg.Cluster, recording: cfg.Recording.Control, edits: cfg.Sources.Edits, publisher: cfg.Events.Publisher,
		files: cfg.UI, port: cfg.Port, ctx: cfg.Context, log: cfg.Logger, mux: http.NewServeMux(),
	}
	if s.cluster.LogHeartbeat <= 0 {
		s.cluster.LogHeartbeat = DefaultLogHeartbeat
	}
	if s.cluster.OperationLog == nil {
		s.cluster.OperationLog = usecase.NewOperationLog(time.Now)
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	s.mux.Handle(APIPrefix+"/", http.StripPrefix(APIPrefix, s.services(cfg)))
	s.mux.HandleFunc("/", s.ui)
	return s, nil
}

// services は、API のサービスをすべて置いたハンドラーを返す。
func (s *Server) services(cfg Config) http.Handler {
	api := http.NewServeMux()
	limit := connect.WithReadMaxBytes(maxRequestBytes)
	api.Handle(uiv1connect.NewClusterServiceHandler(s, limit))
	api.Handle(uiv1connect.NewObjectServiceHandler(objectService{
		types: cfg.Objects.Types, submitter: cfg.Objects.Submitter, namespaces: cfg.Objects.Namespaces, descriptions: cfg.Objects.Descriptions,
		recording: cfg.Recording.Control, submissions: newSubmissions(cfg.Recording.Control), goals: cfg.Goals.Store, space: cfg.Snapshots.space(),
	}, limit))
	captures := newCaptureService(s.ctx, &s.pending, cfg.Snapshots, cfg.Goals.Captures)
	traces := traceService{store: cfg.Recording.Traces, recording: cfg.Recording.Control, goals: cfg.Goals.Store, space: cfg.Snapshots.space(), namespaces: cfg.Objects.Namespaces, retention: cfg.Recording.Retention, deletion: cfg.Recording.Deletion, closeCaptures: captures.closeViews}
	if cfg.Recording.Overhead != nil {
		traces.overhead = newOverheadJob(cfg.Recording.Overhead, s.ctx, &s.pending)
	}
	api.Handle(uiv1connect.NewTraceServiceHandler(traces, limit))
	api.Handle(uiv1connect.NewDetailedFunctionServiceHandler(detailedFunctionService{detailed: cfg.Recording.DetailedFunctions}, limit))
	api.Handle(uiv1connect.NewProbeServiceHandler(probeService{probes: cfg.Recording.Probes, sources: s.cluster.Operations.Sources}, limit))
	api.Handle(uiv1connect.NewSnapshotServiceHandler(newSnapshotService(s.ctx, &s.pending, cfg.Snapshots), limit))
	api.Handle(uiv1connect.NewCaptureServiceHandler(captures, limit))
	api.Handle(uiv1connect.NewBreakpointServiceHandler(breakpointService{breakpoints: cfg.Breakpoints}, limit))
	api.Handle(uiv1connect.NewSourceServiceHandler(sourceService{cfg: cfg.Sources}, limit))
	api.Handle(uiv1connect.NewSourceEditServiceHandler(sourceEditService{edits: cfg.Sources.Edits}, limit))
	api.Handle(uiv1connect.NewFeatureServiceHandler(featureService{cfg: cfg.Features}, limit))
	api.Handle(uiv1connect.NewReleaseServiceHandler(releaseService{releases: cfg.Releases}, limit))
	api.Handle(uiv1connect.NewDiskServiceHandler(diskService{disk: cfg.Disk}, limit))
	api.Handle(uiv1connect.NewToolSettingsServiceHandler(toolSettingsService{cfg: cfg.ToolSettings}, limit))
	api.Handle(uiv1connect.NewGoalServiceHandler(goalService{cfg: cfg.Goals}, limit))
	api.Handle(uiv1connect.NewEventServiceHandler(cfg.Events.Handler, limit))
	api.Handle("/", http.NotFoundHandler())
	return api
}

// Handler は Host と Origin を検査したうえでリクエストを処理する。
func (s *Server) Handler() http.Handler { return guard(s.port, s.mux) }

// Wait は、進行中の操作が終わり、ダンプの中を見るために開いたスナップショットを閉じ終えるのを待つ。Config.Context を
// 終わらせてから呼ぶ。
func (s *Server) Wait() { s.pending.Wait() }

// GetStatus は uiv1connect.ClusterServiceHandler を満たす。
func (s *Server) GetStatus(ctx context.Context, _ *connect.Request[uiv1.GetStatusRequest]) (*connect.Response[uiv1.GetStatusResponse], error) {
	// 操作の名前を状態より先に読む。空なら、操作は状態を読む前に終わっているので、状態は操作のあとのもの。
	op := s.operation()
	states, err := s.cluster.Operations.Status(ctx)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.GetStatusResponse{Components: componentStatesToProto(states), Operation: op}), nil
}

// ListComponents は uiv1connect.ClusterServiceHandler を満たす。
func (s *Server) ListComponents(ctx context.Context, _ *connect.Request[uiv1.ListComponentsRequest]) (*connect.Response[uiv1.ListComponentsResponse], error) {
	defs, err := s.cluster.Components.List(ctx)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.ListComponentsResponse{Components: componentsToProto(defs)}), nil
}

// ListSources は uiv1connect.ClusterServiceHandler を満たす。
func (s *Server) ListSources(ctx context.Context, _ *connect.Request[uiv1.ListSourcesRequest]) (*connect.Response[uiv1.ListSourcesResponse], error) {
	last := s.cluster.Operations.LastStarted()
	resp := &uiv1.ListSourcesResponse{
		Sources:        componentSourcesToProto(s.cluster.Operations.Sources()),
		LastStarted:    componentSourcesToProto(last.Sources),
		LastLaunchMode: launchModeToProto(last.Launch),
		NotRestored:    commonproto.Map(s.cluster.Operations.NotRestored(), restoreProblemToProto),
	}
	if s.cluster.SourceCatalog != nil {
		defs, err := s.cluster.SourceCatalog.Sources(ctx)
		if err != nil {
			return nil, toConnectError(err)
		}
		resp.Defaults = defaultSourcesToProto(defs)
	}
	return connect.NewResponse(resp), nil
}

// defaultSourcesToProto は、ソースの定義 defs のうち、デフォルトの参照先があるものを、ソースの名前ごとに返す。
func defaultSourcesToProto(defs []domain.SourceDefinition) map[string]*commonv1.SourceSpec {
	out := map[string]*commonv1.SourceSpec{}
	for _, d := range defs {
		if d.Default != (domain.SourceSpec{}) {
			out[string(d.Name)] = commonproto.SourceSpecToProto(d.Default)
		}
	}
	return out
}

// GetComponentSettings は uiv1connect.ClusterServiceHandler を満たす。
func (s *Server) GetComponentSettings(ctx context.Context, req *connect.Request[uiv1.GetComponentSettingsRequest]) (*connect.Response[uiv1.GetComponentSettingsResponse], error) {
	name := domain.ComponentName(req.Msg.GetComponent())
	if err := s.checkBuilt(ctx, name); err != nil {
		return nil, err
	}
	report, err := s.cluster.Settings.Get(ctx, name)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(settingsReportToProto(report)), nil
}

// RebuildComponent は uiv1connect.ClusterServiceHandler を満たす。
func (s *Server) RebuildComponent(ctx context.Context, req *connect.Request[uiv1.RebuildComponentRequest]) (*connect.Response[uiv1.RebuildComponentResponse], error) {
	name := domain.ComponentName(req.Msg.GetComponent())
	if err := s.checkBuilt(ctx, name); err != nil {
		return nil, err
	}
	settings := commonproto.SettingsFromProto(req.Msg.GetSettings())
	edit := domain.EditVersionID(req.Msg.GetEdit())
	if edit != "" && s.edits == nil {
		return nil, toConnectError(errNoSourceEdits)
	}
	rebuild := func(ctx context.Context) error {
		if edit == "" {
			_, err := s.cluster.Operations.Rebuild(ctx, name, settings)
			return err
		}
		_, err := s.cluster.Operations.RebuildEdited(ctx, name, settings, edit)
		return err
	}
	if req.Msg.GetRecord() {
		var err error
		if rebuild, err = recordedStart(s.recording, name, rebuild); err != nil {
			return nil, toConnectError(err)
		}
	}
	if err := s.accept("rebuild", rebuild); err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.RebuildComponentResponse{}), nil
}

// checkBuilt は、name が定義にあって、最後の起動でビルドされていることを確かめる。定義になければ not_found を、
// まだビルドしていないか、前の起動から読み戻せなかったなら failed_precondition を返す（裏で始めてから失敗を配信するより、すぐに知らせるため）。
func (s *Server) checkBuilt(ctx context.Context, name domain.ComponentName) error {
	if slices.ContainsFunc(s.cluster.Operations.Sources(), func(c usecase.ComponentSource) bool { return c.Component == name }) {
		return nil
	}
	defs, err := s.cluster.Components.List(ctx)
	if err != nil {
		return toConnectError(err)
	}
	if !slices.ContainsFunc(defs, func(d domain.ComponentDefinition) bool { return d.Name == name }) {
		return connect.NewError(connect.CodeNotFound, fmt.Errorf("component %q: %w", name, domain.ErrNotFound))
	}
	if err := usecase.NotRestoredError(s.cluster.Operations.NotRestored(), name); err != nil {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("component %q: %w", name, err))
	}
	return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("component %q has not been built yet: %w", name, domain.ErrNotReady))
}

// StartCluster は uiv1connect.ClusterServiceHandler を満たす。
func (s *Server) StartCluster(_ context.Context, req *connect.Request[uiv1.StartClusterRequest]) (*connect.Response[uiv1.StartClusterResponse], error) {
	spec, err := startSpecFromProto(req.Msg)
	if err != nil {
		return nil, toConnectError(err)
	}
	start := func(ctx context.Context) error {
		_, err := s.cluster.Operations.Start(ctx, spec)
		return err
	}
	if req.Msg.GetRecord() {
		if start, err = recordedStart(s.recording, "", start); err != nil {
			return nil, toConnectError(err)
		}
	}
	if err := s.accept("start", start); err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.StartClusterResponse{}), nil
}

// StopCluster は uiv1connect.ClusterServiceHandler を満たす。
func (s *Server) StopCluster(context.Context, *connect.Request[uiv1.StopClusterRequest]) (*connect.Response[uiv1.StopClusterResponse], error) {
	if err := s.accept("stop", s.cluster.Operations.Stop); err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.StopClusterResponse{}), nil
}

// ResetData は uiv1connect.ClusterServiceHandler を満たす。
func (s *Server) ResetData(context.Context, *connect.Request[uiv1.ResetDataRequest]) (*connect.Response[uiv1.ResetDataResponse], error) {
	if err := s.accept("reset-data", s.cluster.Operations.ResetData); err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.ResetDataResponse{}), nil
}

// errBusy は、別の操作が進行中であること（起動ボタンの二重押し）。
var errBusy = errors.New("another cluster operation is in progress")

// accept は、長くかかる操作を裏で始めてすぐに戻る。進み具合は cluster-progress と component-state の
// イベントで UI に届く。操作が進行中なら、重ねて始めずに aborted のエラーを返す。
func (s *Server) accept(op string, fn func(ctx context.Context) error) error {
	if !s.op.CompareAndSwap(nil, &op) {
		return connect.NewError(connect.CodeAborted, errBusy)
	}
	s.pending.Add(1)
	s.cluster.OperationLog.Begin(op)
	go func() {
		defer s.pending.Done()
		defer s.op.Store(nil)
		defer s.cluster.OperationLog.End()
		if err := fn(s.ctx); err != nil {
			s.log.Error("cluster operation failed", "op", op, "err", err)
			s.reportFailure(op, err)
		}
	}()
	return nil
}

// restartOperation は、リーダーを失って終わったコンポーネントを、バックエンドが起動し直していること。
const restartOperation = "restart"

// operation は、進行中のクラスタの操作の名前を返す。画面から始めた操作がなくても、バックエンドが起動し直している途中なら、それを
// 返す（ほかの操作は、終わるまで待たされるため）。進行中の操作がなければ空。
func (s *Server) operation() string {
	if op := s.op.Load(); op != nil {
		return *op
	}
	if s.cluster.Operations.Restarting() {
		return restartOperation
	}
	return ""
}

// reportFailure は、操作の失敗を、操作の名前の手順の失敗として UI に配信する。
func (s *Server) reportFailure(op string, cause error) {
	failed := usecase.FailedProgress(usecase.Step(op), "", cause)
	s.cluster.OperationLog.Step(failed)
	data, err := json.Marshal(failed)
	if err != nil {
		return
	}
	// 終了のときに ctx が終わっていても、失敗は配信先に残す。
	if _, err := s.publisher.Publish(context.WithoutCancel(s.ctx), domain.UIEventClusterProgress, data); err != nil {
		s.log.Error("publish failure", "op", op, "err", err)
	}
}

// ui はビルドした UI のファイルを返す。ファイルがなければ index.html を返し、ルーティングは UI に任せる。
func (s *Server) ui(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	if info, err := fs.Stat(s.files, name); err != nil || info.IsDir() {
		name = "index.html"
	}
	f, err := s.files.Open(name)
	if err != nil {
		http.Error(w, "UI is not embedded in this binary: run `mise run build` (it builds the UI before Go), then start the rebuilt binary", http.StatusServiceUnavailable)
		return
	}
	defer f.Close()
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		http.Error(w, "UI file is not seekable", http.StatusInternalServerError)
		return
	}
	info, err := f.Stat()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.ServeContent(w, r, name, info.ModTime(), rs)
}

// toConnectError は、domain のエラーを Connect のエラーの種類にする（エージェントの API と同じ対応、Issue #480）。
// 呼び出しの取り消しと期限切れはその種類にし、対応表にないエラーはサーバーの不具合として internal にする。
// 対応表にあるエラーは、エラーのメタデータの connecterr.Header に種類の名前（tracefs-missing など）を載せる。画面は
// この名前でエラーを見分ける。
func toConnectError(err error) *connect.Error {
	ce := connecterr.New(err, connect.CodeInternal)
	if u, ok := errors.AsType[*domain.UnreadableError](err); ok {
		addUnreadable(ce, u.Items)
	}
	return ce
}
