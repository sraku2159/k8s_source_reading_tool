// Package gopls は port.CodeNavigator の本物の実装。gopls を外部のプロセスとして LSP（stdio）でつなぎ、
// 定義へのジャンプ、実装、呼び出し元、参照の一覧を返す（docs/experiments/0006-code-navigation.md の「選んだ案と理由」）。
// port.TokenClassifier も満たし、gopls の semantic tokens でファイルの語を種類ごとに分けて返す（semtok.go、
// docs/decisions/0034-source-token-colors.md）。
//
// 1つの Navigator は1つの作業ツリー（参照先）を受け持ち、gopls を1つ動かす。参照先ごとに作業ツリーを分け、
// Navigator も参照先ごとに作る。gopls はライブラリとして取り込まず、実行ファイルを動かす（go.mod を変えない）。
//
// 0006 で決めた扱い:
//   - gopls には build.env の GOOS（デフォルト linux）と build.buildFlags のビルドタグ（デフォルト selinux,notest）を渡す。
//     kaidoku-dev が動かすバイナリと同じ条件でソースを読むため。
//   - 問い合わせは、全体の診断の終わりを待たず、読み込みの終わり（$/progress の「Setting up workspace」の終わり）の
//     あとに受け付ける。
//   - gopls は PATH の go コマンドでソースを読み込むので、参照先が求める Go を PATH に置き、GOROOT もその Go に
//     そろえる。Config.Env で渡す。gopls のキャッシュの場所（GOPLSCACHE）も Config.Env で渡す。
//
// 古い参照先は、GOPATH モードで読む（gopls.yaml、layout.go、#805）。
//
// 結果のうち、作業ツリーの外のものは、Config.Libraries のディレクトリの下（標準ライブラリ、モジュールキャッシュ）にあれば
// 絶対パスで返し、ほかは返さない。Kubernetes の外部の依存は作業ツリーの vendor/ に解決されるので、作業ツリーの中として返る。
package gopls

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録名。
const Name = "gopls"

// loadProgressTitle は、gopls がワークスペースの読み込み（go list）を知らせる $/progress の題。
const loadProgressTitle = "Setting up workspace"

// Config は Navigator の設定。
type Config struct {
	// Root は、gopls で読む作業ツリー（参照先）のディレクトリ。go.work か go.mod を含む。
	Root string
	// Gopls は gopls の実行ファイル。空なら PATH の gopls。
	Gopls string
	// Env は gopls のプロセスに足す環境変数（"KEY=VALUE"）。今のプロセスの環境変数に足す。
	// 参照先が求める Go を置いた PATH、GOROOT、GOPLSCACHE などを渡す。
	Env []string
	// GOOS は gopls の build.env の GOOS。空なら linux。
	GOOS string
	// GOPATHDir は、GOPATH モードで読む古い参照先のために、作業ツリーごとの GOPATH（作業ツリーへのシンボリックリンク）を
	// 作るディレクトリ。その参照先を読まないなら空でよい。
	GOPATHDir string
	// Definition は、参照先の読ませ方の定義。Readings が空なら Builtin()。
	Definition Definition
	// Libraries は、ライブラリのソースを置くディレクトリ（標準ライブラリの GOROOT、モジュールキャッシュ。絶対パス）。この下の
	// ファイルの位置を返し、この下のファイルからの問い合わせに答える。空なら、作業ツリーの中だけを扱う。
	Libraries []string
	// BuildTags は gopls の build.buildFlags に渡すビルドタグ。nil なら selinux,notest（Kubernetes のビルドと同じ）。
	BuildTags []string
	// Stderr は gopls の標準エラー出力の行き先。nil なら捨てる。
	Stderr io.Writer
}

// Navigator は port.CodeNavigator の gopls による実装。gopls は最初の問い合わせか Start で起動し、Close で止める。
// gopls が落ちたら、次の問い合わせで起動し直す。
type Navigator struct {
	cfg  Config
	root string // シンボリックリンクを解いた Root の絶対パス
	// layout は、root のファイルを gopls に読ませるパス。
	layout layout
	// libraries は、cfg.Libraries と、そのシンボリックリンクを解いたパス。
	libraries []string

	mu   sync.Mutex
	sess *session
	// overrides は、SetContent で渡した、ディスクと違う中身（リポジトリからの相対パスから中身）。gopls を起動し直したら
	// 開き直す。mu で守る。
	overrides map[string]string
}

var _ port.CodeNavigator = (*Navigator)(nil)

// New は Navigator を作る。gopls はまだ起動しない。
func New(cfg Config) (*Navigator, error) {
	if cfg.Root == "" {
		return nil, errors.New("gopls: Root is empty")
	}
	root, err := filepath.Abs(cfg.Root)
	if err != nil {
		return nil, fmt.Errorf("gopls: %w", err)
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return nil, fmt.Errorf("gopls: root: %w", err)
	}
	if cfg.Gopls == "" {
		cfg.Gopls = "gopls"
	}
	if cfg.GOOS == "" {
		cfg.GOOS = "linux"
	}
	if cfg.BuildTags == nil {
		cfg.BuildTags = []string{"selinux", "notest"}
	}
	if len(cfg.Definition.Readings) == 0 {
		cfg.Definition = Builtin()
	}
	l, err := newLayout(cfg.Definition, root, cfg.GOPATHDir)
	if err != nil {
		return nil, fmt.Errorf("gopls: layout of %s: %w", root, err)
	}
	return &Navigator{cfg: cfg, root: root, layout: l, libraries: withReal(cfg.Libraries)}, nil
}

// withReal は、dirs に、シンボリックリンクを解いたパスを足して返す。まだないディレクトリは、そのままのパスだけにする。
func withReal(dirs []string) []string {
	out := make([]string, 0, 2*len(dirs))
	for _, d := range dirs {
		out = append(out, filepath.Clean(d))
		if real, err := filepath.EvalSymlinks(d); err == nil && real != filepath.Clean(d) {
			out = append(out, real)
		}
	}
	return out
}

// Start は gopls を起動し、ワークスペースの読み込みが終わるまで待つ。参照先を取得したときに呼んで
// gopls のキャッシュを先に作っておくと、使うときの読み込みが速く、メモリも少ない（0006）。
func (n *Navigator) Start(ctx context.Context) error {
	_, err := n.ready(ctx)
	return err
}

// Close は gopls を止める。止めたあとも、次の問い合わせで起動し直す。
func (n *Navigator) Close() error {
	n.mu.Lock()
	s := n.sess
	n.sess = nil
	n.mu.Unlock()
	if s == nil {
		return nil
	}
	return s.shutdown()
}

// SetContent は、作業ツリーのファイル path（リポジトリからの相対パス）を、ディスクの中身の代わりに content として
// gopls に読ませる。ディスクにないファイルも渡せる（書き換えのバージョンで足したファイル）。ClearContent を呼ぶまで、
// 以降の問い合わせの位置と結果は content の行と列で数える。gopls を起動し直しても続く。
func (n *Navigator) SetContent(ctx context.Context, path string, content []byte) error {
	file, err := domain.CleanRepoPath(path)
	if err != nil {
		return err
	}
	if err := n.checkInside(file, true); err != nil {
		return err
	}
	if _, err := n.ready(ctx); err != nil {
		return err
	}
	// 記録と送信を同じロックの中で、その時点の gopls に行う。起動し直しや同じファイルへの同時の呼び出しで、
	// 記録と gopls の中身がずれないように。
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.overrides == nil {
		n.overrides = map[string]string{}
	}
	n.overrides[file] = string(content)
	if n.sess == nil || n.sess.dead() {
		return nil // 次に起動したときに ready が送る。
	}
	return n.setAll(n.sess, file, string(content))
}

// setAll は、file の中身を text にして、file が見えるすべてのパスで s に伝える。
func (n *Navigator) setAll(s *session, file, text string) error {
	for _, abs := range n.layout.paths(file) {
		if err := s.set(abs, text); err != nil {
			return err
		}
	}
	return nil
}

// closeAll は、file が見えるすべてのパスを閉じたことを s に伝える。
func (n *Navigator) closeAll(s *session, file string) error {
	for _, abs := range n.layout.paths(file) {
		if err := s.close(abs); err != nil {
			return err
		}
	}
	return nil
}

// ClearContent は、SetContent で渡した path の中身を外し、gopls にディスクの中身を読ませ直す。ディスクにない
// ファイルは閉じる。SetContent で渡していない path には何もしない。
func (n *Navigator) ClearContent(ctx context.Context, path string) error {
	file, err := domain.CleanRepoPath(path)
	if err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	_, ok := n.overrides[file]
	delete(n.overrides, file)
	s := n.sess
	if !ok || s == nil || s.dead() {
		// 動いている gopls がなければ、次に起動したときにディスクの中身を読む。
		return nil
	}
	// ディスクにないファイルと、作業ツリーの外を指すようになったファイルは、中身を送らずに閉じる。
	if err := n.checkInside(file, false); err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrInvalidPath) {
			return n.closeAll(s, file)
		}
		return err
	}
	b, err := os.ReadFile(filepath.Join(n.root, filepath.FromSlash(file)))
	if err != nil {
		return err
	}
	return n.setAll(s, file, string(b))
}

// checkInside は、作業ツリーの中のシンボリックリンクで外のファイルを読まないことを確かめる。ディスクにない
// ファイルは、allowMissing なら、あるとしたら作業ツリーの中に置かれるとき（宛先のないシンボリックリンクでなく、
// いちばん近くにあるディレクトリが作業ツリーの中）だけ通す。allowMissing でなければ domain.ErrNotFound を返す。
func (n *Navigator) checkInside(file string, allowMissing bool) error {
	abs := filepath.Join(n.root, filepath.FromSlash(file))
	outside := fmt.Errorf("%w: %s points outside the repository", domain.ErrInvalidPath, file)
	real, err := filepath.EvalSymlinks(abs)
	if errors.Is(err, os.ErrNotExist) {
		if !allowMissing {
			return fmt.Errorf("%w: %s", domain.ErrNotFound, file)
		}
		if _, err := os.Lstat(abs); err == nil {
			return outside // 宛先のないシンボリックリンク
		}
		dir, err := existingDir(filepath.Dir(abs))
		if err != nil {
			return err
		}
		if _, ok := relInside(n.root, dir); !ok && dir != n.root {
			return outside
		}
		return nil
	}
	if err != nil {
		return err
	}
	if _, ok := relInside(n.root, real); !ok {
		return outside
	}
	return nil
}

// existingDir は、dir か、その上でいちばん近くにあるディレクトリを、シンボリックリンクをたどった絶対パスで返す。
func existingDir(dir string) (string, error) {
	for {
		real, err := filepath.EvalSymlinks(dir)
		if err == nil {
			return real, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", err
		}
		dir = parent
	}
}

// Definition は port.CodeNavigator を満たす。
func (n *Navigator) Definition(ctx context.Context, pos domain.Position) ([]domain.Position, error) {
	return n.locations(ctx, "textDocument/definition", pos, nil)
}

// Implementations は port.CodeNavigator を満たす。interface からは実装の型を、interface のメソッドからは
// 実装のメソッドを返す。
func (n *Navigator) Implementations(ctx context.Context, pos domain.Position) ([]domain.Position, error) {
	return n.locations(ctx, "textDocument/implementation", pos, nil)
}

// References は port.CodeNavigator を満たす。宣言の位置も含める。
func (n *Navigator) References(ctx context.Context, pos domain.Position) ([]domain.Position, error) {
	return n.locations(ctx, "textDocument/references", pos, map[string]any{"context": map[string]any{"includeDeclaration": true}})
}

// Callers は port.CodeNavigator を満たす。gopls の呼び出しの階層（callHierarchy/incomingCalls）で、
// 呼び出している箇所の位置を返す。gopls は関数を値として渡している箇所（dc.syncHandler = dc.syncDeployment）も
// 呼び出し元として返す（0006）。
func (n *Navigator) Callers(ctx context.Context, pos domain.Position) ([]domain.Position, error) {
	s, doc, err := n.prepare(ctx, pos)
	if err != nil {
		return nil, err
	}
	var items []json.RawMessage
	if err := s.conn.call(ctx, "textDocument/prepareCallHierarchy", doc, &items); err != nil {
		return nil, err
	}
	var out []domain.Position
	for _, item := range items {
		var calls []struct {
			From struct {
				URI string `json:"uri"`
			} `json:"from"`
			FromRanges []lspRange `json:"fromRanges"`
		}
		if err := s.conn.call(ctx, "callHierarchy/incomingCalls", map[string]any{"item": item}, &calls); err != nil {
			return nil, err
		}
		for _, c := range calls {
			for _, r := range c.FromRanges {
				if p, ok := s.toPosition(n.placeOf, c.From.URI, r.Start); ok {
					out = append(out, p)
				}
			}
		}
	}
	return sortPositions(out), nil
}

// locations は Location か Location の配列を返す要求を送り、作業ツリーとライブラリのファイルの位置を返す。
func (n *Navigator) locations(ctx context.Context, method string, pos domain.Position, extra map[string]any) ([]domain.Position, error) {
	s, params, err := n.prepare(ctx, pos)
	if err != nil {
		return nil, err
	}
	for k, v := range extra {
		params[k] = v
	}
	var raw json.RawMessage
	if err := s.conn.call(ctx, method, params, &raw); err != nil {
		return nil, err
	}
	locs, err := decodeLocations(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	var out []domain.Position
	for _, l := range locs {
		if p, ok := s.toPosition(n.placeOf, l.URI, l.Range.Start); ok {
			out = append(out, p)
		}
	}
	return sortPositions(out), nil
}

// prepare はパスを検査し、gopls を用意してファイルを開き、TextDocumentPositionParams を作る。
func (n *Navigator) prepare(ctx context.Context, pos domain.Position) (*session, map[string]any, error) {
	if pos.Line < 1 || pos.Column < 1 {
		return nil, nil, fmt.Errorf("gopls: position %s:%d:%d: line and column start at 1", pos.File, pos.Line, pos.Column)
	}
	abs, err := n.readable(pos.File)
	if err != nil {
		return nil, nil, err
	}
	s, err := n.ready(ctx)
	if err != nil {
		return nil, nil, err
	}
	uri, text, err := s.open(abs)
	if err != nil {
		return nil, nil, err
	}
	lp, err := s.toLSP(text, pos.Line, pos.Column)
	if err != nil {
		return nil, nil, fmt.Errorf("gopls: %s:%d:%d: %w", pos.File, pos.Line, pos.Column, err)
	}
	return s, map[string]any{"textDocument": map[string]any{"uri": uri}, "position": lp}, nil
}

// readable は、問い合わせのファイル file（リポジトリからの相対パスか、ライブラリのファイルの絶対パス）を検査し、gopls に開かせる
// 絶対パスを返す。
func (n *Navigator) readable(file string) (string, error) {
	if filepath.IsAbs(file) {
		return n.libraryFile(file)
	}
	rel, err := domain.CleanRepoPath(file)
	if err != nil {
		return "", err
	}
	n.mu.Lock()
	_, overridden := n.overrides[rel]
	n.mu.Unlock()
	// SetContent で渡したファイルは、ディスクになくてもよい。
	if err := n.checkInside(rel, overridden); err != nil {
		return "", err
	}
	return n.layout.path(rel), nil
}

// libraryFile は、絶対パス file が、シンボリックリンクを解いても Libraries の下にあることを確かめる。
func (n *Navigator) libraryFile(file string) (string, error) {
	clean := filepath.Clean(file)
	real, err := filepath.EvalSymlinks(clean)
	if err != nil || !n.inLibraries(clean) || !n.inLibraries(real) {
		return "", fmt.Errorf("gopls: %q is not a file of a library: %w", file, domain.ErrInvalidPath)
	}
	return clean, nil
}

// inLibraries は、絶対パス abs が Libraries のどれか（シンボリックリンクを解いたパスも）の下にあるかを返す。
func (n *Navigator) inLibraries(abs string) bool {
	return slices.ContainsFunc(n.libraries, func(dir string) bool {
		_, ok := relInside(dir, abs)
		return ok
	})
}

// placeOf は、gopls が返した絶対パス abs を、domain.Position.File の形にする。作業ツリーにも Libraries にもなければ ok を
// false にする。
func (n *Navigator) placeOf(abs string) (string, bool) {
	if file, ok := n.layout.file(abs); ok {
		return file, true
	}
	return filepath.Clean(abs), n.inLibraries(filepath.Clean(abs))
}

// ready は動いている gopls を返す。なければ起動し、読み込みの終わりまで待つ。
func (n *Navigator) ready(ctx context.Context) (*session, error) {
	n.mu.Lock()
	s := n.sess
	if s == nil || s.dead() {
		if s != nil {
			go func() { _ = s.shutdown() }()
		}
		var err error
		if s, err = startSession(n.cfg, n.layout); err != nil {
			n.mu.Unlock()
			return nil, err
		}
		n.sess = s
		// 起動し直した gopls に、SetContent で渡した中身を開き直す。initialize が終わるまで、session がためておく。
		for file, text := range n.overrides {
			if err := n.setAll(s, file, text); err != nil {
				n.mu.Unlock()
				return nil, err
			}
		}
	}
	n.mu.Unlock()
	if err := s.waitLoaded(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// session は動いている1つの gopls。
type session struct {
	cmd      *exec.Cmd
	conn     *conn
	encoding string // gopls と決めた位置の数え方（utf-8 か utf-16）
	// legend は、gopls が semantic tokens で返す値の意味。encoding と同じく initDone が閉じたあとに読む。
	legend   semanticLegend
	loaded   chan struct{}
	initDone chan struct{} // initialize が終わると閉じる。encoding はこれが閉じたあとに読む
	initErr  error         // loaded が閉じたあとに読む
	exited   chan struct{}

	mu       sync.Mutex
	opened   map[string]string // 開いたファイルの URI から中身
	versions map[string]int    // 開いたファイルの URI から、gopls に送った中身のバージョン（didChange のたびに増やす）
	// initialized は、initialized を送ったあと true にする。LSP は initialize の応答の前に通知を送ることを
	// 禁じているので、それまでは opened だけを書き、initialize が終わったあとでまとめて開く。
	initialized bool
	cache       map[string]string // 結果の位置の変換に読んだファイルの中身（utf-16 のときだけ）
}

func startSession(cfg Config, l layout) (*session, error) {
	cmd := exec.Command(cfg.Gopls, "serve")
	cmd.Dir = l.dir
	cmd.Env = slices.Concat(os.Environ(), cfg.Env, l.env)
	cmd.Stderr = cfg.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("gopls: start %s: %w", cfg.Gopls, err)
	}
	s := &session{
		cmd:      cmd,
		loaded:   make(chan struct{}),
		initDone: make(chan struct{}),
		exited:   make(chan struct{}),
		opened:   map[string]string{},
		versions: map[string]int{},
		cache:    map[string]string{},
	}
	settings := goplsSettings(cfg)
	var (
		progress progressTitles
		loadOnce sync.Once
	)
	markLoaded := func() { loadOnce.Do(func() { close(s.loaded) }) }
	s.conn = newConn(stdout, stdin, handlers{
		notify: func(method string, params json.RawMessage) {
			switch method {
			case "window/showMessage", "window/logMessage":
				logError(cfg.Stderr, params)
			case "$/progress":
				if progress.ended(params) == loadProgressTitle {
					markLoaded()
				}
			}
		},
		request: func(method string, params json.RawMessage) (any, error) {
			if method == "workspace/configuration" {
				return configurationReply(params, settings), nil
			}
			return nil, nil // window/workDoneProgress/create など
		},
	})
	go func() {
		_ = cmd.Wait()
		close(s.exited)
	}()
	go s.initialize(l.dir, settings, func(err error) {
		s.initErr = err
		markLoaded()
	})
	return s, nil
}

// goplsSettings は、gopls に渡す設定（GOOS、ビルドタグ、semantic tokens を返すこと）。initialize と
// workspace/configuration の応答に使う。semanticTokens は gopls v0.24.0 では experimental の設定で、
// デフォルトでは返さない（docs/decisions/0034-source-token-colors.md）。
func goplsSettings(cfg Config) map[string]any {
	return map[string]any{
		"env":            map[string]string{"GOOS": cfg.GOOS},
		"buildFlags":     []string{"-tags=" + strings.Join(cfg.BuildTags, ",")},
		"semanticTokens": true,
	}
}

// configurationReply は、workspace/configuration の問い合わせの項目ごとに settings を返す。
func configurationReply(params json.RawMessage, settings any) []any {
	var p struct {
		Items []json.RawMessage `json:"items"`
	}
	_ = json.Unmarshal(params, &p)
	out := make([]any, len(p.Items))
	for i := range out {
		out[i] = settings
	}
	return out
}

// progressTitles は、$/progress の token ごとに、begin で知らされた題を覚える。並行に使ってよい。
type progressTitles struct {
	mu     sync.Mutex
	titles map[string]string
}

// ended は $/progress の通知を1つ読み、それが end なら、その token の begin の題を返す。end でないか、読めなければ空。
func (t *progressTitles) ended(params json.RawMessage) string {
	var p struct {
		Token any `json:"token"`
		Value struct {
			Kind  string `json:"kind"`
			Title string `json:"title"`
		} `json:"value"`
	}
	if json.Unmarshal(params, &p) != nil {
		return ""
	}
	tok := fmt.Sprint(p.Token)
	t.mu.Lock()
	defer t.mu.Unlock()
	if p.Value.Kind == "begin" {
		if t.titles == nil {
			t.titles = map[string]string{}
		}
		t.titles[tok] = p.Value.Title
	}
	if p.Value.Kind != "end" {
		return ""
	}
	return t.titles[tok]
}

// initialize は initialize と initialized を送る。失敗したら fail を呼ぶ。読み込みの終わりは $/progress で知る。
func (s *session) initialize(root string, settings map[string]any, fail func(error)) {
	defer close(s.initDone)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	go func() {
		select {
		case <-s.exited:
			cancel()
		case <-ctx.Done():
		}
	}()
	params := map[string]any{
		"processId":             os.Getpid(),
		"rootUri":               fileURI(root),
		"workspaceFolders":      []map[string]string{{"uri": fileURI(root), "name": filepath.Base(root)}},
		"initializationOptions": settings,
		"capabilities": map[string]any{
			"general":   map[string]any{"positionEncodings": []string{"utf-8", "utf-16"}},
			"window":    map[string]any{"workDoneProgress": true},
			"workspace": map[string]any{"configuration": true, "workspaceFolders": true},
			"textDocument": map[string]any{
				"definition":     map[string]any{"linkSupport": false},
				"implementation": map[string]any{"linkSupport": false},
				"references":     map[string]any{},
				"callHierarchy":  map[string]any{},
				"semanticTokens": semanticTokensCapability(),
			},
		},
	}
	var res struct {
		Capabilities struct {
			PositionEncoding       string `json:"positionEncoding"`
			SemanticTokensProvider struct {
				Legend semanticLegend `json:"legend"`
			} `json:"semanticTokensProvider"`
		} `json:"capabilities"`
	}
	if err := s.conn.call(ctx, "initialize", params, &res); err != nil {
		fail(fmt.Errorf("gopls: %w", err))
		return
	}
	switch res.Capabilities.PositionEncoding {
	case "utf-8":
		s.encoding = "utf-8"
	case "", "utf-16":
		s.encoding = "utf-16" // LSP のデフォルト
	default:
		fail(fmt.Errorf("gopls: unsupported position encoding %q", res.Capabilities.PositionEncoding))
		return
	}
	s.legend = res.Capabilities.SemanticTokensProvider.Legend
	if err := s.conn.notify("initialized", map[string]any{}); err != nil {
		fail(fmt.Errorf("gopls: initialized: %w", err))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initialized = true
	for uri, text := range s.opened {
		if err := s.didOpen(uri, text); err != nil {
			fail(err)
			return
		}
	}
}

// logError は、gopls が window/showMessage と window/logMessage で知らせたエラー（読み込みの失敗など）を w に書く。
// gopls は読み込みに失敗しても「Setting up workspace」を終わらせ、問い合わせに "no package metadata" を返すので、
// 原因はここに出る。
func logError(w io.Writer, params json.RawMessage) {
	if w == nil {
		return
	}
	var m struct {
		Type    int    `json:"type"`
		Message string `json:"message"`
	}
	if json.Unmarshal(params, &m) == nil && m.Type == 1 { // 1: Error
		fmt.Fprintf(w, "gopls: %s\n", m.Message)
	}
}

// waitLoaded は、ワークスペースの読み込みが終わるか、gopls が落ちるか、ctx が終わるまで待つ。
func (s *session) waitLoaded(ctx context.Context) error {
	select {
	case <-s.loaded:
		if s.initErr != nil {
			return s.initErr
		}
		<-s.initDone
		select {
		case <-s.exited:
			return errors.New("gopls: the process exited")
		default:
			return nil
		}
	case <-s.exited:
		return errors.New("gopls: the process exited before loading the workspace")
	case <-ctx.Done():
		return fmt.Errorf("gopls: waiting for the workspace to load: %w", ctx.Err())
	}
}

func (s *session) dead() bool {
	select {
	case <-s.exited:
		return true
	case <-s.conn.closed:
		return true
	default:
		return false
	}
}

// open はファイルを gopls に開いたことを伝え、URI と中身を返す。開いたファイルは開いたままにする。
func (s *session) open(abs string) (string, string, error) {
	uri := fileURI(abs)
	s.mu.Lock()
	defer s.mu.Unlock()
	if text, ok := s.opened[uri]; ok {
		return uri, text, nil
	}
	b, err := os.ReadFile(abs)
	if err != nil {
		return "", "", err
	}
	text := string(b)
	if err := s.didOpen(uri, text); err != nil {
		return "", "", err
	}
	return uri, text, nil
}

// set は、ファイル abs の中身を text にして gopls に伝える。開いていなければ開き、開いていれば中身を置き換える。
func (s *session) set(abs, text string) error {
	uri := fileURI(abs)
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.opened[uri]
	if !ok || !s.initialized {
		return s.didOpen(uri, text)
	}
	if old == text {
		return nil
	}
	version := s.versions[uri] + 1
	if err := s.conn.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": version},
		"contentChanges": []map[string]any{{"text": text}},
	}); err != nil {
		return fmt.Errorf("gopls: didChange: %w", err)
	}
	s.opened[uri] = text
	s.versions[uri] = version
	delete(s.cache, abs)
	return nil
}

// close は、ファイル abs を閉じたことを gopls に伝える。開いていなければ何もしない。
func (s *session) close(abs string) error {
	uri := fileURI(abs)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.opened[uri]; !ok {
		return nil
	}
	if !s.initialized {
		delete(s.opened, uri)
		delete(s.versions, uri)
		return nil
	}
	if err := s.conn.notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": uri}}); err != nil {
		return fmt.Errorf("gopls: didClose: %w", err)
	}
	delete(s.opened, uri)
	delete(s.versions, uri)
	return nil
}

// didOpen は、uri を text で開いたことを gopls に伝える。initialize が終わる前は opened に書くだけにする。
// s.mu を持って呼ぶ。
func (s *session) didOpen(uri, text string) error {
	if !s.initialized {
		s.opened[uri] = text
		return nil
	}
	if err := s.conn.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{"uri": uri, "languageId": "go", "version": 1, "text": text},
	}); err != nil {
		return fmt.Errorf("gopls: didOpen: %w", err)
	}
	s.opened[uri] = text
	s.versions[uri] = 1
	return nil
}

// toLSP は1から数える行とバイトの列を、LSP の位置にする。
// ファイルにない行や列にはエラーを返す。
func (s *session) toLSP(text string, line, column int) (lspPosition, error) {
	ch, err := byteColumnToUTF16(text, line, column)
	if err != nil {
		return lspPosition{}, err
	}
	if s.encoding == "utf-8" {
		ch = column - 1
	}
	return lspPosition{Line: line - 1, Character: ch}, nil
}

// toPosition は LSP の位置を domain.Position にする。place は、絶対パスを Position.File の形にする関数（Navigator.placeOf）。
func (s *session) toPosition(place func(string) (string, bool), uri string, lp lspPosition) (domain.Position, bool) {
	abs, err := uriPath(uri)
	if err != nil {
		return domain.Position{}, false
	}
	file, ok := place(abs)
	if !ok {
		return domain.Position{}, false
	}
	col := lp.Character + 1
	if s.encoding == "utf-16" {
		text, err := s.text(abs)
		if err != nil {
			return domain.Position{}, false
		}
		if col, err = utf16ToByteColumn(text, lp.Line+1, lp.Character); err != nil {
			return domain.Position{}, false
		}
	}
	return domain.Position{File: file, Line: lp.Line + 1, Column: col}, true
}

func (s *session) text(abs string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.opened[fileURI(abs)]; ok {
		return t, nil
	}
	if t, ok := s.cache[abs]; ok {
		return t, nil
	}
	b, err := os.ReadFile(abs)
	if err != nil {
		return "", err
	}
	s.cache[abs] = string(b)
	return string(b), nil
}

// shutdown は shutdown と exit を送り、gopls が終わるのを少し待ってから止める。
func (s *session) shutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.conn.call(ctx, "shutdown", nil, nil)
	_ = s.conn.notify("exit", nil)
	_ = s.conn.close()
	select {
	case <-s.exited:
		return nil
	case <-time.After(5 * time.Second):
		_ = s.cmd.Process.Kill()
		<-s.exited
		return nil
	}
}

type lspPosition struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type lspRange struct {
	Start lspPosition `json:"start"`
	End   lspPosition `json:"end"`
}

type lspLocation struct {
	URI   string   `json:"uri"`
	Range lspRange `json:"range"`
}

// decodeLocations は、Location、Location の配列、null のどれかを読む。
func decodeLocations(raw json.RawMessage) ([]lspLocation, error) {
	t := strings.TrimSpace(string(raw))
	switch {
	case t == "" || t == "null":
		return nil, nil
	case strings.HasPrefix(t, "["):
		var locs []lspLocation
		err := json.Unmarshal(raw, &locs)
		return locs, err
	default:
		var l lspLocation
		if err := json.Unmarshal(raw, &l); err != nil {
			return nil, err
		}
		return []lspLocation{l}, nil
	}
}

// sortPositions は位置を並べ、重なりを除く。
func sortPositions(ps []domain.Position) []domain.Position {
	slices.SortFunc(ps, func(a, b domain.Position) int {
		if c := strings.Compare(a.File, b.File); c != 0 {
			return c
		}
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		return a.Column - b.Column
	})
	return slices.Compact(ps)
}
