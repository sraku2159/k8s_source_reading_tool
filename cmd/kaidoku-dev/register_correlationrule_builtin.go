package main

import (
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 組み込みの関連付けのルールの登録。
func init() {
	correlationRules.Register(builtin.Name, func(Env) ([]port.CorrelationRule, error) { return builtin.Rules() })
}
