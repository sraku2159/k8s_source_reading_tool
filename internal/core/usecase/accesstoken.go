package usecase

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 外部のサービス（GitHub）のトークンの設定（docs/decisions/0040-tool-settings.md）。環境変数、画面で保存したものの順に使う。
// トークンの値は Token でだけ返す。状態、エラー、文字列にした AccessToken には入れない。

// AccessTokenSource は、使っているトークンを、どこから渡したか。
type AccessTokenSource string

const (
	// TokenMissing は、トークンがないこと。
	TokenMissing AccessTokenSource = "missing"
	// TokenFromSaved は、画面で保存したトークンを使っていること。
	TokenFromSaved AccessTokenSource = "saved"
	// TokenFromEnv は、環境変数のトークンを使っていること。画面で保存したものは使わない。
	TokenFromEnv AccessTokenSource = "env"
)

// AccessTokenStatus は、トークンの設定の状態。値は持たない。
type AccessTokenStatus struct {
	Source AccessTokenSource
	// SavedAt は、画面で保存した時刻。保存していないか、読めなければゼロ値。
	SavedAt time.Time
	// Problem は、保存したトークンを読めない理由。読めていれば nil。
	Problem error
}

// AccessTokenStore は、画面で保存したトークンを1つ残す所。
type AccessTokenStore interface {
	// Load は、残したトークンと、残した時刻を返す。なければ空とゼロ値を返す。
	Load() (string, time.Time, error)
	// Save は、前のトークンと置き換えて残し、残した時刻を返す。
	Save(token string) (time.Time, error)
	// Delete は、残したトークンを消す。なければ何もしない。
	Delete() error
}

// AccessTokenOwner は、トークンを試して分かったこと。
type AccessTokenOwner struct {
	// Login は、トークンのユーザーの名前。
	Login string
	// Scopes は、トークンに付いている権限（GitHub の classic のトークンの scope）。分からなければ空。
	Scopes []string
}

// ErrTokenRejected は、サービスがトークンを受け付けなかったこと。
var ErrTokenRejected = errors.New("the token was rejected")

// AccessTokenConfig は AccessToken の入力。
type AccessTokenConfig struct {
	// FromEnv は、環境変数のトークン。なければ空。
	FromEnv string
	// Store は、画面で保存したトークンを残す所。要る。
	Store AccessTokenStore
	// Check は、token をサービスに試す。受け付けなければ ErrTokenRejected を返す。要る。
	Check func(ctx context.Context, token string) (AccessTokenOwner, error)
}

// AccessToken は、外部のサービスのトークン1つを持つ。
type AccessToken struct {
	env   string
	store AccessTokenStore
	check func(ctx context.Context, token string) (AccessTokenOwner, error)

	mu      sync.Mutex
	saved   string
	savedAt time.Time
	problem error
}

// NewAccessToken は AccessToken を返す。保存したトークンを読めなくても、エラーにはせず Status で知らせる。
func NewAccessToken(cfg AccessTokenConfig) (*AccessToken, error) {
	if cfg.Store == nil || cfg.Check == nil {
		return nil, errors.New("access token: Store and Check are required")
	}
	t := &AccessToken{env: strings.TrimSpace(cfg.FromEnv), store: cfg.Store, check: cfg.Check}
	saved, at, err := cfg.Store.Load()
	if err == nil && saved != "" {
		err = checkAccessToken(saved)
	}
	if err != nil {
		t.problem = err
		return t, nil
	}
	t.saved, t.savedAt = saved, at
	return t, nil
}

// String は、ログなどに値を出さないための形。
func (t *AccessToken) String() string { return "access token (redacted)" }

// GoString は String と同じ。
func (t *AccessToken) GoString() string { return t.String() }

// Token は、使うトークンの値を返す。なければ空。
func (t *AccessToken) Token() string {
	if t.env != "" {
		return t.env
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.saved
}

// Status は、どのトークンを使っているかを返す。
func (t *AccessToken) Status() AccessTokenStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := AccessTokenStatus{Source: TokenMissing, SavedAt: t.savedAt, Problem: t.problem}
	switch {
	case t.env != "":
		s.Source = TokenFromEnv
	case t.saved != "":
		s.Source = TokenFromSaved
	}
	return s
}

// errTokenFromEnv は、環境変数のトークンを使っているので、画面から入れ替えられないこと。
var errTokenFromEnv = fmt.Errorf("the token is given by an environment variable: %w", domain.ErrNotReady)

// Set は、token（前後の空白は除く）を前のトークンと置き換えて残し、使い始める。環境変数のトークンを使っているときは
// domain.ErrNotReady、トークンの形でなければ domain.ErrInvalidArgument を返す。残せなければ、前のトークンのままにする。
func (t *AccessToken) Set(token string) error {
	if t.env != "" {
		return errTokenFromEnv
	}
	token = strings.TrimSpace(token)
	if err := checkAccessToken(token); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	at, err := t.store.Save(token)
	if err != nil {
		return fmt.Errorf("save the token: %w", err)
	}
	t.saved, t.savedAt, t.problem = token, at, nil
	return nil
}

// Delete は、画面で保存したトークンを消し、使うのをやめる。環境変数のトークンを使っているときも、保存したものは消せる。
func (t *AccessToken) Delete() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.store.Delete(); err != nil {
		return fmt.Errorf("delete the token: %w", err)
	}
	t.saved, t.savedAt, t.problem = "", time.Time{}, nil
	return nil
}

// Check は、いま使っているトークンをサービスに試す。トークンがなければ domain.ErrNotReady を返す。
func (t *AccessToken) Check(ctx context.Context) (AccessTokenOwner, error) {
	token := t.Token()
	if token == "" {
		return AccessTokenOwner{}, fmt.Errorf("no token is set: %w", domain.ErrNotReady)
	}
	return t.check(ctx, token)
}

// accessTokenPattern は、トークンとして受け取る文字。空白や改行が入った貼り間違いを、送る前に見つける。
var accessTokenPattern = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]+$`)

// maxAccessTokenLength は、受け取るトークンの長さの上限。ファイルの中身などを貼ったときに断る。GitHub のトークンは 255 文字まで。
const maxAccessTokenLength = 1024

// checkAccessToken は、token がトークンの形かを確かめる。エラーの文に値は入れない。
func checkAccessToken(token string) error {
	if len(token) > maxAccessTokenLength || !accessTokenPattern.MatchString(token) {
		return fmt.Errorf("not in the form of a token: %w", domain.ErrInvalidArgument)
	}
	return nil
}
