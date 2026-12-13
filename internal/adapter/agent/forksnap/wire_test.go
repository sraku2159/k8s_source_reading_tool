package forksnap

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"reflect"
	"syscall"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestWireErrorRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		in   error
		want error
	}{
		{fmt.Errorf("x: %w", domain.ErrNotFound), domain.ErrNotFound},
		{fmt.Errorf("x: %w", binfo.ErrNotFound), domain.ErrNotFound},
		{fmt.Errorf("x: %w", os.ErrNotExist), domain.ErrNotFound},
		{syscall.ESRCH, domain.ErrNotFound},
		{fmt.Errorf("x: %w", domain.ErrInvalidArgument), domain.ErrInvalidArgument},
		{fmt.Errorf("x: %w", ErrClosed), ErrClosed},
		{fmt.Errorf("x: %w", ErrUnsupported), ErrUnsupported},
	} {
		got := fromWireError(toWireError(tc.in))
		if !errors.Is(got, tc.want) {
			t.Errorf("%v: got %v, want it to wrap %v", tc.in, got, tc.want)
		}
		if got.Error() == "" {
			t.Errorf("%v: empty message", tc.in)
		}
	}
	if got := fromWireError(toWireError(errors.New("other"))); got == nil || errors.Is(got, domain.ErrNotFound) {
		t.Errorf("other error = %v", got)
	}
	if fromWireError(toWireError(nil)) != nil {
		t.Error("nil did not round-trip")
	}
}

func TestWirePatchesRoundTrip(t *testing.T) {
	in := []Patch{{Addr: 0x4a1b20, Orig: []byte{0x48, 0x8b}}, {Addr: 0x10, Orig: []byte{0xd5}}}
	w := toWirePatches(in)
	if w[0].Addr != "0x4a1b20" || w[0].Orig != "488b" {
		t.Errorf("wire = %+v", w)
	}
	got, err := fromWirePatches(w)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(in) {
		t.Fatalf("got %+v", got)
	}
	for i := range in {
		if got[i].Addr != in[i].Addr || !bytes.Equal(got[i].Orig, in[i].Orig) {
			t.Errorf("patch %d = %+v, want %+v", i, got[i], in[i])
		}
	}
	for _, bad := range []wirePatch{{Addr: "zz", Orig: "00"}, {Addr: "0x1", Orig: "0"}, {Addr: "0x1", Orig: ""}} {
		if _, err := fromWirePatches([]wirePatch{bad}); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("%+v: err = %v, want ErrInvalidArgument", bad, err)
		}
	}
}

func TestWireHitRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 13, 1, 2, 3, 4, time.UTC)
	in := Hit{Function: "main.handle", TID: 7, Goroutine: 9, Child: 11, Paused: 3 * time.Millisecond, At: at}
	got := fromWireHit(toWireHit(in))
	if !reflect.DeepEqual(got, in) {
		t.Errorf("got %+v, want %+v", got, in)
	}
	in.Child, in.Err = 0, fmt.Errorf("fork: %w", domain.ErrNotFound)
	got = fromWireHit(toWireHit(in))
	if got.Child != 0 || !errors.Is(got.Err, domain.ErrNotFound) {
		t.Errorf("failed hit = %+v", got)
	}
}

func TestWireTargetsRoundTrip(t *testing.T) {
	in := []Target{{Function: "a", Limit: 1}, {Function: "b", Limit: 3}}
	if got := fromWireTargets(toWireTargets(in)); !reflect.DeepEqual(got, in) {
		t.Errorf("got %+v", got)
	}
}
