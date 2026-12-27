package forksnap

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"syscall"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// ヘルパー（RunHelper）とエージェント（Helper）は、ヘルパーの標準入力と標準出力で、1行に1つの JSON を
// やり取りする。どの行も、下の型のフィールドのどれか1つだけを持つ。
//
// エージェントからヘルパー（helperRequest）:
//
//	{"set":{"id":1,"targets":[{"function":"main.handle","limit":3}]}}  スナップショットを取る関数を置き換える
//	{"ack":{"id":1}}                                                    patches を受け取った（int3 を書いてよい）
//	{"close":{}}                                                        int3 を戻して終わる
//
// ヘルパーからエージェント（helperEvent）:
//
//	{"ready":{}}                                アタッチした
//	{"fatal":{"kind":"not_found","message":…}}   アタッチできなかった（このあと終わる）
//	{"patches":{"id":1,"patches":[{"addr":"0x4b90ca","orig":"55"}]}}  int3 を書く前に、書く箇所を知らせる
//	{"result":{"id":1,"error":null}}            set の結果
//	{"forked":{"function":…,"child":…}}         子プロセスを作った（形は hit と同じ。続く hit がなければ、エージェントが捨てる）
//	{"hit":{"function":…,"tid":…,"goroutine":…,"child":…,"paused_ns":…,"at":…,"error":null}}

// helperRequest はエージェントからヘルパーへの1行。
type helperRequest struct {
	Set   *setRequest `json:"set,omitempty"`
	Ack   *ackRequest `json:"ack,omitempty"`
	Close *struct{}   `json:"close,omitempty"`
}

type setRequest struct {
	ID      int64        `json:"id"`
	Targets []wireTarget `json:"targets"`
}

type wireTarget struct {
	Function string `json:"function"`
	Limit    int    `json:"limit"`
}

type ackRequest struct {
	ID int64 `json:"id"`
}

// helperEvent はヘルパーからエージェントへの1行。
type helperEvent struct {
	Ready   *struct{}     `json:"ready,omitempty"`
	Fatal   *wireError    `json:"fatal,omitempty"`
	Patches *patchesEvent `json:"patches,omitempty"`
	Result  *resultEvent  `json:"result,omitempty"`
	Forked  *wireHit      `json:"forked,omitempty"`
	Hit     *wireHit      `json:"hit,omitempty"`
}

type patchesEvent struct {
	ID      int64       `json:"id"`
	Patches []wirePatch `json:"patches"`
}

// wirePatch は Patch。アドレスは 0x を付けた16進、元の機械語は16進の文字列。
type wirePatch struct {
	Addr string `json:"addr"`
	Orig string `json:"orig"`
}

type resultEvent struct {
	ID    int64      `json:"id"`
	Error *wireError `json:"error"`
}

type wireHit struct {
	Function  string     `json:"function"`
	TID       int        `json:"tid"`
	Goroutine int64      `json:"goroutine"`
	Child     int        `json:"child"`
	PausedNs  int64      `json:"paused_ns"`
	At        time.Time  `json:"at"`
	Error     *wireError `json:"error"`
}

// wireError は、プロセスをまたいで errors.Is で見分けられるよう、エラーの種類を添える。
type wireError struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

// エラーの種類。
const (
	kindNotFound        = "not_found"
	kindInvalidArgument = "invalid_argument"
	kindClosed          = "closed"
	kindUnsupported     = "unsupported"
	kindOther           = "other"
)

// toWireError は err を種類つきの形にする。nil なら nil。
func toWireError(err error) *wireError {
	if err == nil {
		return nil
	}
	return &wireError{Kind: errorKind(err), Message: err.Error()}
}

func errorKind(err error) string {
	switch {
	case errors.Is(err, domain.ErrNotFound), errors.Is(err, binfo.ErrNotFound),
		errors.Is(err, os.ErrNotExist), errors.Is(err, syscall.ESRCH):
		return kindNotFound
	case errors.Is(err, domain.ErrInvalidArgument):
		return kindInvalidArgument
	case errors.Is(err, ErrClosed):
		return kindClosed
	case errors.Is(err, ErrUnsupported):
		return kindUnsupported
	default:
		return kindOther
	}
}

// fromWireError は、ヘルパーのエラーを、種類に合うエラーを包んだエラーに戻す。nil なら nil。
func fromWireError(w *wireError) error {
	if w == nil {
		return nil
	}
	var base error
	switch w.Kind {
	case kindNotFound:
		base = domain.ErrNotFound
	case kindInvalidArgument:
		base = domain.ErrInvalidArgument
	case kindClosed:
		base = ErrClosed
	case kindUnsupported:
		base = ErrUnsupported
	default:
		return fmt.Errorf("forksnap helper: %s", w.Message)
	}
	return fmt.Errorf("forksnap helper: %s: %w", w.Message, base)
}

func toWireTargets(targets []Target) []wireTarget {
	out := make([]wireTarget, len(targets))
	for i, t := range targets {
		out[i] = wireTarget{Function: t.Function, Limit: t.Limit}
	}
	return out
}

func fromWireTargets(targets []wireTarget) []Target {
	out := make([]Target, len(targets))
	for i, t := range targets {
		out[i] = Target{Function: t.Function, Limit: t.Limit}
	}
	return out
}

func toWirePatches(patches []Patch) []wirePatch {
	out := make([]wirePatch, len(patches))
	for i, p := range patches {
		out[i] = wirePatch{Addr: "0x" + strconv.FormatUint(p.Addr, 16), Orig: hex.EncodeToString(p.Orig)}
	}
	return out
}

func fromWirePatches(patches []wirePatch) ([]Patch, error) {
	out := make([]Patch, len(patches))
	for i, p := range patches {
		addr, err := strconv.ParseUint(p.Addr, 0, 64)
		if err != nil {
			return nil, fmt.Errorf("forksnap: patch address %q: %w", p.Addr, errors.Join(domain.ErrInvalidArgument, err))
		}
		orig, err := hex.DecodeString(p.Orig)
		if err != nil || len(orig) == 0 {
			return nil, fmt.Errorf("forksnap: patch bytes %q at %s: %w", p.Orig, p.Addr, domain.ErrInvalidArgument)
		}
		out[i] = Patch{Addr: addr, Orig: orig}
	}
	return out, nil
}

func toWireHit(h Hit) *wireHit {
	return &wireHit{Function: h.Function, TID: h.TID, Goroutine: h.Goroutine, Child: h.Child,
		PausedNs: int64(h.Paused), At: h.At, Error: toWireError(h.Err)}
}

func fromWireHit(w *wireHit) Hit {
	return Hit{Function: w.Function, TID: w.TID, Goroutine: w.Goroutine, Child: w.Child,
		Paused: time.Duration(w.PausedNs), At: w.At, Err: fromWireError(w.Error)}
}
