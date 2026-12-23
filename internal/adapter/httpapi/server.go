// Package httpapi は、UI のための API（api/ui/v1 の ClusterService と EventService を Connect で）と、
// ビルドした UI の配信を行う。API は /api/ の下に置く（UI の生成したクライアントの baseUrl は /api）。
// イベントの配信は eventpublisher/eventrpc の Publisher を EventService として置く。
//
// UI と API は localhost だけで待ち受け、Host と Origin のヘッダーを検査する（guard.go）。
package httpapi

import (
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

// Config は Server を組み立てる入力。
type Config struct {
	Cluster Cluster
	// Components は、全体図に描くコンポーネントの定義。
	Components port.ComponentCatalog
	// SourceCatalog は、ソースの定義。起動の画面に、指定しなければ使うバージョンを出す。nil なら出さない。
	SourceCatalog port.SourceCatalog
	// Settings は、詳細ページに並べる設定値と feature gate。
	Settings SettingsView
	// Logs は、詳細ページのログ（ビルドのログと実行のログ）。
	Logs port.LogSource
	// Objects は、送信できるオブジェクトの種類、テンプレート、スキーマ。
	Objects port.ObjectTypeSource
	// Submitter は、オブジェクトの送信先。
	Submitter port.ObjectSubmitter
	// Traces は、保存したトレースの読み出し元（トレースの一覧、取得、ステップの値）。
	Traces port.TraceStore
	// Recording は、記録の開始と停止。nil なら記録の操作は failed_precondition を返し、送信しても記録を始めない。
	Recording Recording
	// Overhead は追跡の重さの測定（usecase.OverheadMeter）。nil なら測る要求は failed_precondition を返す。
	// 測定は Context の寿命で裏で続ける。
	Overhead OverheadMeter
	// Snapshots は、スナップショットを取り、一覧し、消す。nil なら取ると消すは failed_precondition、一覧は空を返す。
	Snapshots Snapshots
	// SnapshotReader は、スナップショットのダンプを開いて中を見る。nil ならダンプの中を見る要求は
	// failed_precondition を返す。開いたダンプは、どの要求にも使われないまま SnapshotViewIdle が過ぎるか、
	// スナップショットを消すか、Context が終わったら閉じる。
	SnapshotReader port.SnapshotReader
	// SnapshotViewIdle は、開いたダンプ（Captures で開いたスナップショットも）を使われないまま開いておく時間。0 なら DefaultSnapshotViewIdle。
	SnapshotViewIdle time.Duration
	// Captures は、詳しく記録する関数の入口で取ったスナップショットの目録と、開く・消す操作。nil なら一覧は空、
	// ほかは failed_precondition を返す。開いたスナップショットは、どの要求にも使われないまま SnapshotViewIdle が
	// 過ぎるか、消すか、Context が終わったら閉じる。
	Captures port.CaptureStore
	// CaptureSpace は、次の記録で要るスナップショットの量の見積もりと、記録を始める直前に古いものから消す操作
	// （docs/decisions/0033-capture-space.md）。nil か Captures が nil なら、EstimateCaptureSpace は空を返し、
	// 送信と記録の開始の evict_captures は何もしない。
	CaptureSpace CaptureSpace
	// Breakpoints は、ブレークポイントの操作。nil なら一覧は空、ほかは failed_precondition を返す。
	Breakpoints Breakpoints
	// DetailedFunctions は、詳しく記録する関数の一覧と指定。nil なら一覧は空、指定と解除は failed_precondition を返す。
	DetailedFunctions DetailedFunctions
	// Sources は、スタックのフレームから開くソースコードと、定義と実装と呼び出し元の一覧。nil なら failed_precondition を返す。
	Sources Sources
	// LineDetails は、ソースコードで選んだ行の周辺情報（行を変更した PR、行で判定している feature gate）。
	// nil なら failed_precondition を返す。
	LineDetails LineDetails
	// TraceReadings は、トレースを記録したときのソース（usecase.TraceReadings）。nil なら、trace_id を添えた要求に
	// failed_precondition を返す。
	TraceReadings TraceReadings
	// NameDefinitions は、名前から引く定義の位置（説明パネルの定義）。nil なら failed_precondition を返す。
	NameDefinitions NameDefinitions
	// NameReferences は、名前を使っている箇所（説明パネルの関連）。nil なら failed_precondition を返す。
	NameReferences NameReferences
	// UsageDocs は、名前が出てくる公式ドキュメントのページ（説明パネルの使い方）。nil なら failed_precondition を返す。
	UsageDocs UsageDocs
	// Probes は、観測する箇所の一覧と、足す・外す・戻す。nil なら failed_precondition を返す。
	Probes Probes
	// Features は、選んだ参照先で使える機能の一覧。nil なら failed_precondition を返す。
	Features Features
	// Definitions は、外の定義の報告と読み直し。nil なら failed_precondition を返す。
	Definitions Definitions
	// StartPreviews は、起動すると何が起きるかの見込みを返す。nil なら failed_precondition を返す。
	StartPreviews StartPreviews
	// VersionSkews は、バージョンの組み合わせが公式の範囲に入るかを調べる。nil なら failed_precondition を返す。
	VersionSkews VersionSkews
	// Disk は、ディスクの使用量の一覧と、ビルドの前の空きの見込み。nil なら failed_precondition を返す。
	Disk Disk
	// SourceEdits は、ソースを書き換えた版を残し、返す。nil なら SourceEditService と、版を重ねる RebuildComponent は
	// failed_precondition を返す。
	SourceEdits SourceEdits
	// Goals は、ゴールを作り、読み、書き換え、消す（usecase.Goals）。nil なら GoalService は failed_precondition を返す。
	// 送信と記録の開始で goal_id を添えたときも、これでトレースをゴールに足す（nil なら failed_precondition）。
	Goals Goals
	// GoalCaptures は、ゴールに結んだトレースに付いた、関数の入口で取ったスナップショットを返す。nil なら、goal_id を添えた
	// ListCaptures は空を返す。
	GoalCaptures GoalCaptures
	// CurrentGoal は、今のゴールを開き、返す（usecase.GoalBreakpoints）。Breakpoints にも同じものを渡すと、置く・外すが
	// 今のゴールに残る。nil なら OpenGoal は failed_precondition を返し、GetCurrentGoal はゴールを返さない。
	CurrentGoal CurrentGoal
	// LogHeartbeat は、ログの流れで空の応答を送る間隔。0 なら DefaultLogHeartbeat。
	LogHeartbeat time.Duration
	// Events は EventService の実装（eventpublisher/eventrpc の Publisher）。
	Events uiv1connect.EventServiceHandler
	// Publisher は、操作が失敗したときの結果を cluster-progress のイベントで UI に届ける先。
	// 手順に入る前の失敗（指定の誤りなど）は、手順の進み具合としては配信されないので、ここで補う。
	Publisher port.EventPublisher
	// UI はビルドした UI のファイル。index.html がなければ、UI を開いたときにビルドが要ることを知らせる。
	UI fs.FS
	// Port は待ち受けているポート。Host と Origin の検査に使う。
	Port string
	// Context は、起動、停止、データの初期化のように長くかかる操作の寿命。リクエストが終わっても続けるため、
	// リクエストの ctx は使わない。終わったら進行中の操作も止める。
	Context context.Context
	Logger  *slog.Logger
}

// Server は API と UI を配信する。API の ClusterService を実装する。
type Server struct {
	cfg Config
	log *slog.Logger
	mux *http.ServeMux
	// op は進行中のクラスタの操作の名前。進行中の操作がなければ nil。
	op atomic.Pointer[string]
	// logHeartbeat は、cfg.LogHeartbeat が 0 ならデフォルトにしたもの。
	logHeartbeat time.Duration
	pending      sync.WaitGroup
}

var _ uiv1connect.ClusterServiceHandler = (*Server)(nil)

// New は Server を返す。
func New(cfg Config) (*Server, error) {
	switch {
	case cfg.Cluster == nil:
		return nil, errors.New("httpapi: Cluster is required")
	case cfg.Components == nil:
		return nil, errors.New("httpapi: Components is required")
	case cfg.Settings == nil:
		return nil, errors.New("httpapi: Settings is required")
	case cfg.Logs == nil:
		return nil, errors.New("httpapi: Logs is required")
	case cfg.Objects == nil:
		return nil, errors.New("httpapi: Objects is required")
	case cfg.Submitter == nil:
		return nil, errors.New("httpapi: Submitter is required")
	case cfg.Traces == nil:
		return nil, errors.New("httpapi: Traces is required")
	case cfg.Events == nil:
		return nil, errors.New("httpapi: Events is required")
	case cfg.Publisher == nil:
		return nil, errors.New("httpapi: Publisher is required")
	case cfg.UI == nil:
		return nil, errors.New("httpapi: UI is required")
	case cfg.Port == "":
		return nil, errors.New("httpapi: Port is required")
	case cfg.Context == nil:
		return nil, errors.New("httpapi: Context is required")
	}
	s := &Server{cfg: cfg, log: cfg.Logger, mux: http.NewServeMux(), logHeartbeat: cfg.LogHeartbeat}
	if s.logHeartbeat <= 0 {
		s.logHeartbeat = DefaultLogHeartbeat
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	api := http.NewServeMux()
	api.Handle(uiv1connect.NewClusterServiceHandler(s, connect.WithReadMaxBytes(maxRequestBytes)))
	// スナップショットの見積もりと記録の前に消す操作は、スナップショットの目録があるときだけ使う。
	var space CaptureSpace
	if cfg.Captures != nil {
		space = cfg.CaptureSpace
	}
	api.Handle(uiv1connect.NewObjectServiceHandler(objectService{types: cfg.Objects, submitter: cfg.Submitter, recording: cfg.Recording, goals: cfg.Goals, space: space}, connect.WithReadMaxBytes(maxRequestBytes)))
	traces := traceService{store: cfg.Traces, recording: cfg.Recording, goals: cfg.Goals, space: space}
	if cfg.Overhead != nil {
		traces.overhead = newOverheadJob(cfg.Overhead, cfg.Context, &s.pending)
	}
	api.Handle(uiv1connect.NewTraceServiceHandler(traces, connect.WithReadMaxBytes(maxRequestBytes)))
	snapshots := snapshotService{snapshots: cfg.Snapshots}
	if cfg.SnapshotReader != nil {
		snapshots.views = newOpenViews(openSnapshotDump(cfg.SnapshotReader), cfg.SnapshotViewIdle)
		context.AfterFunc(cfg.Context, snapshots.views.closeAll)
	}
	api.Handle(uiv1connect.NewSnapshotServiceHandler(snapshots, connect.WithReadMaxBytes(maxRequestBytes)))
	captures := newCaptureService(cfg.Captures, cfg.GoalCaptures, space, cfg.SnapshotViewIdle)
	context.AfterFunc(cfg.Context, captures.closeAll)
	api.Handle(uiv1connect.NewCaptureServiceHandler(captures, connect.WithReadMaxBytes(maxRequestBytes)))
	api.Handle(uiv1connect.NewBreakpointServiceHandler(breakpointService{breakpoints: cfg.Breakpoints}, connect.WithReadMaxBytes(maxRequestBytes)))
	api.Handle(uiv1connect.NewDetailedFunctionServiceHandler(detailedFunctionService{detailed: cfg.DetailedFunctions}, connect.WithReadMaxBytes(maxRequestBytes)))
	api.Handle(uiv1connect.NewProbeServiceHandler(probeService{probes: cfg.Probes, sources: cfg.Cluster.Sources}, connect.WithReadMaxBytes(maxRequestBytes)))
	api.Handle(uiv1connect.NewSourceServiceHandler(sourceService{sources: cfg.Sources, lines: cfg.LineDetails, traces: cfg.TraceReadings, names: cfg.NameDefinitions, refs: cfg.NameReferences, usage: cfg.UsageDocs}, connect.WithReadMaxBytes(maxRequestBytes)))
	api.Handle(uiv1connect.NewSourceEditServiceHandler(sourceEditService{edits: cfg.SourceEdits}, connect.WithReadMaxBytes(maxRequestBytes)))
	api.Handle(uiv1connect.NewFeatureServiceHandler(featureService{features: cfg.Features, definitions: cfg.Definitions, skews: cfg.VersionSkews}, connect.WithReadMaxBytes(maxRequestBytes)))
	api.Handle(uiv1connect.NewDiskServiceHandler(diskService{disk: cfg.Disk}, connect.WithReadMaxBytes(maxRequestBytes)))
	api.Handle(uiv1connect.NewGoalServiceHandler(goalService{goals: cfg.Goals, current: cfg.CurrentGoal}, connect.WithReadMaxBytes(maxRequestBytes)))
	api.Handle(uiv1connect.NewEventServiceHandler(cfg.Events, connect.WithReadMaxBytes(maxRequestBytes)))
	api.Handle("/", http.NotFoundHandler())
	s.mux.Handle(APIPrefix+"/", http.StripPrefix(APIPrefix, api))
	s.mux.HandleFunc("/", s.ui)
	return s, nil
}

// Handler は Host と Origin を検査したうえでリクエストを処理する。
func (s *Server) Handler() http.Handler { return guard(s.cfg.Port, s.mux) }

// Wait は、進行中の操作が終わるのを待つ。cfg.Context を終わらせてから呼ぶ。
func (s *Server) Wait() { s.pending.Wait() }

// GetStatus は uiv1connect.ClusterServiceHandler を満たす。
func (s *Server) GetStatus(ctx context.Context, _ *connect.Request[uiv1.GetStatusRequest]) (*connect.Response[uiv1.GetStatusResponse], error) {
	// 操作の名前を状態より先に読む。空なら、操作は状態を読む前に終わっているので、状態は操作のあとのもの。
	op := s.operation()
	states, err := s.cfg.Cluster.Status(ctx)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.GetStatusResponse{Components: componentStatesToProto(states), Operation: op}), nil
}

// ListComponents は uiv1connect.ClusterServiceHandler を満たす。
func (s *Server) ListComponents(ctx context.Context, _ *connect.Request[uiv1.ListComponentsRequest]) (*connect.Response[uiv1.ListComponentsResponse], error) {
	defs, err := s.cfg.Components.List(ctx)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.ListComponentsResponse{Components: componentsToProto(defs)}), nil
}

// ListSources は uiv1connect.ClusterServiceHandler を満たす。
func (s *Server) ListSources(ctx context.Context, _ *connect.Request[uiv1.ListSourcesRequest]) (*connect.Response[uiv1.ListSourcesResponse], error) {
	last := s.cfg.Cluster.LastStarted()
	resp := &uiv1.ListSourcesResponse{
		Sources:        componentSourcesToProto(s.cfg.Cluster.Sources()),
		LastStarted:    componentSourcesToProto(last.Sources),
		LastLaunchMode: launchModeToProto(last.Launch),
	}
	if s.cfg.SourceCatalog != nil {
		defs, err := s.cfg.SourceCatalog.Sources(ctx)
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
	report, err := s.cfg.Settings.Get(ctx, name)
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
	if edit != "" && s.cfg.SourceEdits == nil {
		return nil, toConnectError(errNoSourceEdits)
	}
	rebuild := func(ctx context.Context) error {
		if edit == "" {
			_, err := s.cfg.Cluster.Rebuild(ctx, name, settings)
			return err
		}
		_, err := s.cfg.Cluster.RebuildEdited(ctx, name, settings, edit)
		return err
	}
	if req.Msg.GetRecord() {
		var err error
		if rebuild, err = recordedStart(s.cfg.Recording, name, rebuild); err != nil {
			return nil, toConnectError(err)
		}
	}
	if err := s.accept("rebuild", rebuild); err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.RebuildComponentResponse{}), nil
}

// checkBuilt は、name が定義にあって、最後の起動でビルドされていることを確かめる。定義になければ not_found を、
// まだビルドしていなければ failed_precondition を返す（裏で始めてから失敗を配信するより、すぐに知らせるため）。
func (s *Server) checkBuilt(ctx context.Context, name domain.ComponentName) error {
	if slices.ContainsFunc(s.cfg.Cluster.Sources(), func(c usecase.ComponentSource) bool { return c.Component == name }) {
		return nil
	}
	defs, err := s.cfg.Components.List(ctx)
	if err != nil {
		return toConnectError(err)
	}
	if !slices.ContainsFunc(defs, func(d domain.ComponentDefinition) bool { return d.Name == name }) {
		return connect.NewError(connect.CodeNotFound, fmt.Errorf("component %q: %w", name, domain.ErrNotFound))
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
		_, err := s.cfg.Cluster.Start(ctx, spec)
		return err
	}
	if req.Msg.GetRecord() {
		if start, err = recordedStart(s.cfg.Recording, "", start); err != nil {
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
	if err := s.accept("stop", s.cfg.Cluster.Stop); err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.StopClusterResponse{}), nil
}

// ResetData は uiv1connect.ClusterServiceHandler を満たす。
func (s *Server) ResetData(context.Context, *connect.Request[uiv1.ResetDataRequest]) (*connect.Response[uiv1.ResetDataResponse], error) {
	if err := s.accept("reset-data", s.cfg.Cluster.ResetData); err != nil {
		return nil, err
	}
	return connect.NewResponse(&uiv1.ResetDataResponse{}), nil
}

// errBusy は、別の操作が進行中であること（起動ボタンの二重押し）。
var errBusy = errors.New("another cluster operation is in progress")

// accept は、長くかかる操作を裏で始めてすぐに戻る。進み具合は cluster-progress と component-state の
// イベントで UI に届く。操作が進行中なら、重ねて始めずに aborted の誤りを返す。
func (s *Server) accept(op string, fn func(ctx context.Context) error) error {
	if !s.op.CompareAndSwap(nil, &op) {
		return connect.NewError(connect.CodeAborted, errBusy)
	}
	s.pending.Add(1)
	go func() {
		defer s.pending.Done()
		defer s.op.Store(nil)
		if err := fn(s.cfg.Context); err != nil {
			s.log.Error("cluster operation failed", "op", op, "err", err)
			s.reportFailure(op, err)
		}
	}()
	return nil
}

// operation は、進行中のクラスタの操作の名前を返す。進行中の操作がなければ空。
func (s *Server) operation() string {
	if op := s.op.Load(); op != nil {
		return *op
	}
	return ""
}

// reportFailure は、操作の失敗を、操作の名前の手順の失敗として UI に配信する。
func (s *Server) reportFailure(op string, cause error) {
	data, err := json.Marshal(usecase.ProgressEvent{Step: usecase.Step(op), Status: usecase.StatusFailed, Error: cause.Error()})
	if err != nil {
		return
	}
	// 終了のときに ctx が終わっていても、失敗は配信先に残す。
	if _, err := s.cfg.Publisher.Publish(context.WithoutCancel(s.cfg.Context), domain.UIEventClusterProgress, data); err != nil {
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
	if info, err := fs.Stat(s.cfg.UI, name); err != nil || info.IsDir() {
		name = "index.html"
	}
	f, err := s.cfg.UI.Open(name)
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

// toConnectError は、domain の誤りを Connect の誤りの種類にする（エージェントの API と同じ対応、Issue #480）。
// 呼び出しの取り消しと期限切れはその種類にし、対応表にない誤りはサーバーの不具合として internal にする。
// 対応表にある誤りは、誤りのメタデータの connecterr.Header に種類の名前（tracefs-missing など）を載せる。画面は
// この名前で誤りを見分ける。
func toConnectError(err error) error {
	return connecterr.New(err, connect.CodeInternal)
}
