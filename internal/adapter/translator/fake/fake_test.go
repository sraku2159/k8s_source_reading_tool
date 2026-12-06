package fake_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/translator/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunTranslator(t, func(t *testing.T) contract.TranslatorFixture {
		const en = "The number of deployment objects that are allowed to sync concurrently."
		return contract.TranslatorFixture{
			Translator: fake.Translator{Dictionary: map[domain.Language]map[string]string{
				domain.LanguageJapanese: {en: "同時に同期できる Deployment の数。"},
			}},
			English: en,
		}
	})
}
