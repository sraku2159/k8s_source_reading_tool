package main

import "testing"

func TestFeatureGateRegistration(t *testing.T) {
	if _, err := featureGateSources.Select(Env{WorkDir: t.TempDir()}, map[string]string{"featuregatesource": "source"}); err != nil {
		t.Errorf("featuregatesource=source: %v", err)
	}
}
