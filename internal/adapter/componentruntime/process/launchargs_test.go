package process

import (
	"errors"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestLaunchArgs(t *testing.T) {
	lookup := func(name string) (string, bool) {
		v, ok := map[string]string{"host:etcd": "10.0.0.2", "bind": "0.0.0.0", "name": "apiserver"}[name]
		return v, ok
	}
	tests := []struct {
		name     string
		def      domain.ComponentDefinition
		changes  domain.ArgChanges
		settings domain.Settings
		args     []string
		reqs     []domain.CertificateRequest
		err      error
	}{
		{
			name: "ひな形を埋め、設定値を後ろに足す",
			def:  domain.ComponentDefinition{Args: []string{"--etcd=https://{{host:etcd}}:2379", "--bind={{bind}}"}},
			settings: domain.Settings{
				Flags:        map[string]string{"v": "2", "audit": "x"},
				FeatureGates: map[string]bool{"B": false, "A": true},
			},
			args: []string{"--etcd=https://10.0.0.2:2379", "--bind=0.0.0.0", "--audit=x", "--v=2", "--feature-gates=A=true,B=false"},
		},
		{
			name:     "変更を加えてからひな形を埋め、設定値はその後ろに足す",
			def:      domain.ComponentDefinition{Args: []string{"--etcd=https://{{host:etcd}}:2379", "--gone={{nope}}"}},
			changes:  domain.ArgChanges{Remove: []string{"gone"}, Add: []string{"--bind={{bind}}"}},
			settings: domain.Settings{Flags: map[string]string{"bind": "1.2.3.4"}},
			args:     []string{"--etcd=https://10.0.0.2:2379", "--bind=0.0.0.0", "--bind=1.2.3.4"},
		},
		{
			name: "証明書の要求の IP と名前を分ける",
			def: domain.ComponentDefinition{Certificates: []domain.CertificateRequest{
				{Name: "serving", DNSNames: []string{"{{name}}", "localhost"}, IPAddresses: []string{"{{host:etcd}}", "{{name}}"}},
			}},
			args: []string{},
			reqs: []domain.CertificateRequest{{Name: "serving", DNSNames: []string{"apiserver", "localhost"}, IPAddresses: []string{"10.0.0.2"}}},
		},
		{
			name: "引数の知らない名前はエラー",
			def:  domain.ComponentDefinition{Args: []string{"{{nope}}"}},
			err:  domain.ErrInvalidArgument,
		},
		{
			name: "証明書の知らない名前もエラー",
			def:  domain.ComponentDefinition{Certificates: []domain.CertificateRequest{{Name: "c", DNSNames: []string{"{{nope}}"}}}},
			err:  domain.ErrInvalidArgument,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args, reqs, err := launchArgs(tt.def, tt.changes, tt.settings, lookup)
			if !errors.Is(err, tt.err) {
				t.Fatalf("err = %v, want %v", err, tt.err)
			}
			if tt.err != nil {
				return
			}
			if !slices.Equal(args, tt.args) {
				t.Errorf("args = %q, want %q", args, tt.args)
			}
			if len(reqs) != len(tt.reqs) {
				t.Fatalf("reqs = %+v, want %+v", reqs, tt.reqs)
			}
			for i := range reqs {
				if !slices.Equal(reqs[i].DNSNames, tt.reqs[i].DNSNames) || !slices.Equal(reqs[i].IPAddresses, tt.reqs[i].IPAddresses) {
					t.Errorf("reqs[%d] = %+v, want %+v", i, reqs[i], tt.reqs[i])
				}
			}
		})
	}
}

// 引数で受け取った定義を書き換えない。
func TestLaunchArgsDoesNotChangeTheDefinition(t *testing.T) {
	def := domain.ComponentDefinition{
		Args:         []string{"{{bind}}"},
		Certificates: []domain.CertificateRequest{{Name: "c", DNSNames: []string{"{{bind}}"}}},
	}
	lookup := func(string) (string, bool) { return "0.0.0.0", true }
	if _, _, err := launchArgs(def, domain.ArgChanges{}, domain.Settings{Flags: map[string]string{"v": "1"}}, lookup); err != nil {
		t.Fatal(err)
	}
	if def.Args[0] != "{{bind}}" || def.Certificates[0].DNSNames[0] != "{{bind}}" || def.Certificates[0].IPAddresses != nil {
		t.Errorf("definition changed: %+v", def)
	}
}
