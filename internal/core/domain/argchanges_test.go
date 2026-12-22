package domain_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestArgChangesApply(t *testing.T) {
	args := []string{"--secure-port=6443", "--allow-privileged", "--service-account-issuer=https://example.test?a=b", "--service-account-issuer-other=x"}
	for _, c := range []struct {
		name    string
		changes domain.ArgChanges
		want    []string
	}{
		{name: "no changes", want: args},
		{name: "remove by the whole name", changes: domain.ArgChanges{Remove: []string{"service-account-issuer", "not-there"}},
			want: []string{"--secure-port=6443", "--allow-privileged", "--service-account-issuer-other=x"}},
		{name: "remove a flag without a value", changes: domain.ArgChanges{Remove: []string{"allow-privileged"}},
			want: []string{"--secure-port=6443", "--service-account-issuer=https://example.test?a=b", "--service-account-issuer-other=x"}},
		{name: "add after the definition", changes: domain.ArgChanges{Add: []string{"--storage-backend=etcd3"}},
			want: append(slices.Clone(args), "--storage-backend=etcd3")},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := slices.Clone(args)
			if got := c.changes.Apply(args); !slices.Equal(got, c.want) {
				t.Errorf("Apply = %q, want %q", got, c.want)
			}
			if !slices.Equal(args, before) {
				t.Errorf("Apply changed its input to %q", args)
			}
		})
	}
}

func TestArgChangesValidate(t *testing.T) {
	good := domain.ArgChanges{Remove: []string{"service-account-issuer"}, Add: []string{"--storage-backend=etcd3", "--profiling"},
		Env: []string{"ETCD_UNSUPPORTED_ARCH=arm64", "EMPTY=", "_A1=b=c {{name}}"}}
	if err := good.Validate(); err != nil {
		t.Errorf("Validate(%+v) = %v", good, err)
	}
	for _, bad := range []domain.ArgChanges{
		{Remove: []string{""}},
		{Remove: []string{"--v"}},
		{Remove: []string{"v=2"}},
		{Add: []string{"storage-backend=etcd3"}},
		{Add: []string{"--=x"}},
		{Env: []string{"NAME"}},
		{Env: []string{"=x"}},
		{Env: []string{"1A=x"}},
		{Env: []string{"A-B=x"}},
		{Env: []string{"A=x\x00B=y"}},
		{Env: []string{"LD_PRELOAD=/tmp/x.so"}},
	} {
		if err := bad.Validate(); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Validate(%+v) = %v, want ErrInvalidArgument", bad, err)
		}
	}
}
