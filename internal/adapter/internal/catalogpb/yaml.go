package catalogpb

import (
	"fmt"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"sigs.k8s.io/yaml"
)

// UnmarshalYAML は、YAML か JSON で書いた定義のファイルの中身 b を、protobuf の JSON の形（protojson）で m に読む。
// 知らない項目と、同じ項目を2回書いたものは誤りにする。
func UnmarshalYAML(b []byte, m proto.Message) error {
	j, err := yaml.YAMLToJSONStrict(b)
	if err != nil {
		return fmt.Errorf("parse yaml: %w", err)
	}
	return protojson.Unmarshal(j, m)
}
