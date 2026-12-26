package x509_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agentcredentialissuer/internal/credtest"
	agentx509 "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agentcredentialissuer/x509"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestAgentCredentialIssuer(t *testing.T) {
	contract.RunAgentCredentialIssuer(t, func(t *testing.T) contract.AgentCredentialIssuerFixture {
		return contract.AgentCredentialIssuerFixture{Issuer: agentx509.New(agentx509.Config{}), Definition: credtest.Definition()}
	})
}

func TestAgentCredentialIssuerWithDir(t *testing.T) {
	contract.RunAgentCredentialIssuer(t, func(t *testing.T) contract.AgentCredentialIssuerFixture {
		return contract.AgentCredentialIssuerFixture{Issuer: agentx509.New(agentx509.Config{Dir: t.TempDir()}), Definition: credtest.Definition()}
	})
}

// clock は、テストで進められる時刻。
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func issue(t *testing.T, i *agentx509.Issuer, def domain.RuntimeDefinition) map[string]domain.AgentCredentials {
	t.Helper()
	creds, err := i.Issue(context.Background(), def)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	return creds
}

func TestIssueWithoutDirMakesANewCAEachTime(t *testing.T) {
	i := agentx509.New(agentx509.Config{})
	def := credtest.Definition()
	first, second := issue(t, i, def), issue(t, i, def)
	if bytes.Equal(first["etcd-0"].CA, second["etcd-0"].CA) {
		t.Error("two Issue calls without a directory returned the same CA")
	}
}

func TestIssueReusesWhatIsInTheDirectory(t *testing.T) {
	dir := t.TempDir()
	c := &clock{t: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)}
	def := credtest.Definition()
	first := issue(t, agentx509.New(agentx509.Config{Dir: dir, Now: c.now}), def)

	// 別の Issuer（次の `up`）で、少し時間がたってから呼んでも、同じものを返す。
	c.t = c.t.Add(100 * 24 * time.Hour)
	second := issue(t, agentx509.New(agentx509.Config{Dir: dir, Now: c.now}), def)
	if !reflect.DeepEqual(first, second) {
		t.Fatal("the second Issue with the same directory returned other credentials")
	}

	sub := filepath.Join(dir, def.Name)
	info, err := os.Stat(sub)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Errorf("directory permission %o, want 700", perm)
	}
	entries, err := os.ReadDir(sub)
	if err != nil {
		t.Fatal(err)
	}
	// 認証局、コンテナ3つ、バックエンドのクライアントの、証明書と鍵。
	if len(entries) != 2*5 {
		t.Errorf("%d files in %s, want 10", len(entries), sub)
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("%s has permission %o, want 600", e.Name(), perm)
		}
	}
}

func TestIssueRenewsWhenTheCAIsCloseToItsEnd(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after time.Duration
	}{
		{"LessThanRenewLeft", agentx509.DefaultValidity - agentx509.DefaultRenew + time.Hour},
		{"Expired", agentx509.DefaultValidity + time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			c := &clock{t: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)}
			def := credtest.Definition()
			first := issue(t, agentx509.New(agentx509.Config{Dir: dir, Now: c.now}), def)
			c.t = c.t.Add(tc.after)
			second := issue(t, agentx509.New(agentx509.Config{Dir: dir, Now: c.now}), def)
			for name := range first {
				if bytes.Equal(first[name].CA, second[name].CA) || bytes.Equal(first[name].Cert, second[name].Cert) {
					t.Errorf("box %q kept its CA or certificate", name)
				}
			}
			// 作り直したものは、そのあと使い回す。
			third := issue(t, agentx509.New(agentx509.Config{Dir: dir, Now: c.now}), def)
			if !reflect.DeepEqual(second, third) {
				t.Error("the renewed credentials were not reused")
			}
		})
	}
}

func TestIssueRenewsBrokenFiles(t *testing.T) {
	dir := t.TempDir()
	def := credtest.Definition()
	i := agentx509.New(agentx509.Config{Dir: dir})
	first := issue(t, i, def)

	// コンテナ1つの鍵を壊すと、そのコンテナの証明書だけを作り直す。
	if err := os.WriteFile(filepath.Join(dir, def.Name, "box-etcd-0.key"), []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	second := issue(t, i, def)
	if bytes.Equal(first["etcd-0"].Cert, second["etcd-0"].Cert) {
		t.Error("etcd-0 kept the certificate whose key was broken")
	}
	if !bytes.Equal(first["etcd-0"].CA, second["etcd-0"].CA) || !bytes.Equal(first["backend"].Cert, second["backend"].Cert) {
		t.Error("a broken box key renewed more than that box")
	}

	// 認証局の鍵を壊すと、全部を作り直す。
	if err := os.WriteFile(filepath.Join(dir, def.Name, "ca.key"), []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	third := issue(t, i, def)
	for name := range second {
		if bytes.Equal(second[name].CA, third[name].CA) || bytes.Equal(second[name].Cert, third[name].Cert) {
			t.Errorf("box %q kept its CA or certificate after the CA key broke", name)
		}
	}
	if bytes.Equal(second["backend"].ClientCert, third["backend"].ClientCert) {
		t.Error("the backend kept its client certificate after the CA key broke")
	}
}

func TestIssueRejectsARelativeDirectory(t *testing.T) {
	_, err := agentx509.New(agentx509.Config{Dir: "relative"}).Issue(context.Background(), credtest.Definition())
	if !errors.Is(err, domain.ErrInvalidPath) {
		t.Fatalf("Issue with a relative directory: %v, want %v", err, domain.ErrInvalidPath)
	}
}
