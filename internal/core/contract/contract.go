// Package contract は、拡張点ごとの共通の契約テストを定義する。
//
// 実装は、自分のパッケージのテストから Run<interface 名> を呼び、本物の実装とフェイク実装の両方が
// 同じテストを通ることを確かめる（要件の「拡張性の受入条件」）。各 Run 関数は、テストごとに
// 新しい実装と、その実装に合わせた入力（Fixture）を返す関数を受け取る。
package contract

import (
	"context"
	"errors"
	"testing"
	"time"
)

// WaitTimeout は、非同期の結果を待つ上限。実際の追跡やビルドでも足りる長さにする。
const WaitTimeout = 10 * time.Second

// QuietPeriod は、何も起きないことを確かめるときに待つ長さ。
const QuietPeriod = 300 * time.Millisecond

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func receive[T any](t *testing.T, ch <-chan T, timeout time.Duration, what string) T {
	t.Helper()
	select {
	case v, ok := <-ch:
		if !ok {
			t.Fatalf("%s: channel closed before a value arrived", what)
		}
		return v
	case <-time.After(timeout):
		t.Fatalf("%s: nothing arrived within %s", what, timeout)
	}
	var zero T
	return zero
}

func expectQuiet[T any](t *testing.T, ch <-chan T, what string) {
	t.Helper()
	select {
	case v, ok := <-ch:
		if ok {
			t.Fatalf("%s: unexpected value %+v", what, v)
		}
	case <-time.After(QuietPeriod):
	}
}

func expectClosed[T any](t *testing.T, ch <-chan T, what string) {
	t.Helper()
	deadline := time.After(WaitTimeout)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatalf("%s: channel was not closed within %s", what, WaitTimeout)
		}
	}
}

func expectErrorIs(t *testing.T, err, target error, what string) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("%s: got error %v, want errors.Is(err, %v)", what, err, target)
	}
}

func must(t *testing.T, err error, what string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}
