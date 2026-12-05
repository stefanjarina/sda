package config

import (
	"fmt"
	"sort"

	"github.com/go-viper/mapstructure/v2"
	"go.yaml.in/yaml/v3"
)

// decodeYAML decodes YAML into out (which may hold defaults: keys absent from
// the document keep them) and returns the keys out does not know, e.g.
// "portconflict" or "connect[0].clii". Unknown keys are usually typos; callers
// report them as errors (config validate) or warnings (other commands).
func decodeYAML(data []byte, out any) ([]string, error) {
	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, nil
	}
	var md mapstructure.Metadata
	dec, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		Result:           out,
		Metadata:         &md,
		WeaklyTypedInput: true,
		// Keys match exactly (mapstructure's default ignores case), so a
		// wrong-case key is reported as unknown instead of silently applied.
		MatchName: func(mapKey, fieldName string) bool { return mapKey == fieldName },
	})
	if err != nil {
		return nil, err
	}
	if err := dec.Decode(raw); err != nil {
		return nil, fmt.Errorf("%v", err)
	}
	sort.Strings(md.Unused)
	return md.Unused, nil
}
