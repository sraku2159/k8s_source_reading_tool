package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tokenclassifier/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	const path = "nav/nav.go"
	content := []byte("package nav\n\nfunc F(x int) int { return x }\n")
	tokens := []domain.SourceToken{
		{Line: 1, Column: 1, Length: 7, Kind: domain.SourceTokenKeyword},
		{Line: 1, Column: 9, Length: 3, Kind: domain.SourceTokenPackage},
		{Line: 3, Column: 1, Length: 4, Kind: domain.SourceTokenKeyword},
		{Line: 3, Column: 6, Length: 1, Kind: domain.SourceTokenFunction},
		{Line: 3, Column: 8, Length: 1, Kind: domain.SourceTokenParameter},
		{Line: 3, Column: 10, Length: 3, Kind: domain.SourceTokenType},
		{Line: 3, Column: 15, Length: 3, Kind: domain.SourceTokenType},
		{Line: 3, Column: 21, Length: 6, Kind: domain.SourceTokenKeyword},
		{Line: 3, Column: 28, Length: 1, Kind: domain.SourceTokenParameter},
	}
	contract.RunTokenClassifier(t, func(t *testing.T) contract.TokenClassifierFixture {
		c := fake.New()
		if err := c.Set(path, tokens); err != nil {
			t.Fatal(err)
		}
		return contract.TokenClassifierFixture{
			Classifier:   c,
			Existing:     path,
			ReadExisting: func(*testing.T) []byte { return content },
			Want:         []domain.SourceToken{tokens[3], tokens[4], tokens[8]},
		}
	})
}

func TestSetRejectsInvalidPaths(t *testing.T) {
	if err := fake.New().Set("../outside.go", nil); err == nil {
		t.Error("Set(../outside.go) = nil, want an error")
	}
}
