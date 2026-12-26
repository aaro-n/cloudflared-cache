package cache

// Config-layer mechanism (D43, Accepted): each configuration source is
// parsed into a ConfigLayer of Optional fields, layers are merged in
// CFG-006 priority order, and the result is validated once as a plain
// value-field Config. Strict validation (lowercase canonical keys, no
// null, no duplicate keys, no aliases) applies only to the cache config
// subtree; it must not change how the rest of a cloudflared main config
// parses.

import (
	"bytes"
	"fmt"
	"reflect"
	"time"

	"gopkg.in/yaml.v3"
)

// Optional records whether one source explicitly set a field. Unset
// fields inherit from lower-priority sources.
type Optional[T any] struct {
	Set   bool
	Value T
}

func (o *Optional[T]) UnmarshalYAML(node *yaml.Node) error {
	// Nulls are rejected by the node walk before decoding; this guard
	// keeps the invariant if the walk is ever bypassed.
	if node.Tag == "!!null" {
		return fmt.Errorf("null is not a valid cache config value")
	}
	o.Set = true
	return node.Decode(&o.Value)
}

// FlexDuration parses config durations via ParseDuration (Go syntax plus
// "d"/"w" suffixes) so the layer sees the same grammar as env/JSON.
type FlexDuration time.Duration

func (d *FlexDuration) UnmarshalYAML(node *yaml.Node) error {
	var s string
	if err := node.Decode(&s); err != nil {
		return err
	}
	v, err := ParseDuration(s)
	if err != nil {
		return err
	}
	*d = FlexDuration(v)
	return nil
}

// FlexByteSize parses config sizes via ParseByteSize ("2GiB", "1024").
type FlexByteSize int64

func (b *FlexByteSize) UnmarshalYAML(node *yaml.Node) error {
	var s string
	if err := node.Decode(&s); err != nil {
		return err
	}
	v, err := ParseByteSize(s)
	if err != nil {
		return err
	}
	*b = FlexByteSize(v)
	return nil
}

// ConfigLayer mirrors Config field-for-field (enforced by
// TestLayerConfigFieldSync). Only the observability group is nested, to
// match the documented YAML schema; everything else mirrors Config's Go
// field names so the reflection walk in applyLayer can pair them.
type ConfigLayer struct {
	Enabled           Optional[bool]         `yaml:"enabled"`
	DiskPath          Optional[string]       `yaml:"directory"`
	MaxSize           Optional[FlexByteSize] `yaml:"max_size"`
	MaxObjectSize     Optional[FlexByteSize] `yaml:"max_object_size"`
	MinFreeBytes      Optional[FlexByteSize] `yaml:"min_free_bytes"`
	MemoryIndexBudget Optional[FlexByteSize] `yaml:"memory_index_budget"`
	Durability        Optional[Durability]   `yaml:"durability"`

	Defaults struct {
		TTL   Optional[FlexDuration] `yaml:"ttl"`
		Grace Optional[FlexDuration] `yaml:"grace"`
		Keep  Optional[FlexDuration] `yaml:"keep"`
	} `yaml:"defaults"`

	Stale struct {
		ServeOnOriginError Optional[bool]         `yaml:"serve_on_origin_error"`
		MaxStale           Optional[FlexDuration] `yaml:"max_stale"`
		Allow500           Optional[bool]         `yaml:"allow_500"`
	} `yaml:"stale"`

	Probe struct {
		Enabled               Optional[bool]         `yaml:"enabled"`
		Interval              Optional[FlexDuration] `yaml:"-"`
		Scheduler             Optional[string]       `yaml:"scheduler"`
		ScanInterval          Optional[FlexDuration] `yaml:"scan_interval"`
		MinInterval           Optional[FlexDuration] `yaml:"min_interval"`
		MaxInterval           Optional[FlexDuration] `yaml:"max_interval"`
		Concurrency           Optional[int]          `yaml:"concurrency"`
		Rate                  Optional[Rate]         `yaml:"rate"`
		Timeout               Optional[FlexDuration] `yaml:"timeout"`
		MaxDownload           Optional[FlexByteSize] `yaml:"max_download_bytes"`
		BackoffMin            Optional[FlexDuration] `yaml:"failure_backoff_min"`
		BackoffMax            Optional[FlexDuration] `yaml:"failure_backoff_max"`
		NotFoundConfirmations Optional[int]          `yaml:"not_found_confirmations"`
		NotFoundRecheck       Optional[FlexDuration] `yaml:"not_found_recheck"`
	} `yaml:"probe"`

	Admin struct {
		Enabled   Optional[bool]   `yaml:"enabled"`
		Listen    Optional[string] `yaml:"listen"`
		TokenFile Optional[string] `yaml:"token_file"`
	} `yaml:"admin"`

	Logging struct {
		Level  Optional[LoggingLevel]  `yaml:"level"`
		Output Optional[LoggingOutput] `yaml:"output"`
		File   Optional[string]        `yaml:"file"`
		Format Optional[LoggingFormat] `yaml:"format"`
	} `yaml:"logging"`

	Observability struct {
		Metrics      Optional[bool] `yaml:"metrics"`
		XCacheHeader Optional[bool] `yaml:"x_cache_header"`
		StatusHeader Optional[bool] `yaml:"status_header"`
		RedactHost   Optional[bool] `yaml:"redact_host"`
	} `yaml:"observability"`

	Rules Optional[[]Rule] `yaml:"rules"`

	SitesDirectory Optional[string] `yaml:"sites_directory"`
}

// UnmarshalYAML decodes a rule element using the documented nested shape
// (match/cache), reusing yamlRule, with unknown keys rejected. Null
// values and duplicate/case-invalid keys are rejected by the node walk.
func (r *Rule) UnmarshalYAML(node *yaml.Node) error {
	blob, err := yaml.Marshal(node)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(blob))
	dec.KnownFields(true)
	var yr yamlRule
	if err := dec.Decode(&yr); err != nil {
		return err
	}
	conv, err := yr.toRule()
	if err != nil {
		return err
	}
	*r = conv
	return nil
}

// applyLayer overlays one layer onto cfg. Fields not explicitly Set are
// left untouched; Rules are replaced wholesale (never appended). The
// reflection walk pairs ConfigLayer and Config fields by name, so field
// drift fails loudly instead of silently dropping a setting.
func applyLayer(cfg *Config, layer ConfigLayer) error {
	cv, lv := reflect.ValueOf(cfg).Elem(), reflect.ValueOf(layer)
	if err := applyValue(cv, lv, "cache"); err != nil {
		return err
	}
	// Derived *Set markers are not ConfigLayer fields: record every explicit
	// setting here so D55/PD-07 sees the source fact even when the value equals
	// the default. Markers are only ever set to true; a later layer that leaves
	// the field unset must not clear an earlier explicit setting.
	if layer.MemoryIndexBudget.Set {
		cfg.MemoryIndexBudgetSet = true
	}
	if layer.Probe.Enabled.Set {
		cfg.Probe.EnabledSet = true
	}
	if layer.Stale.ServeOnOriginError.Set {
		cfg.Stale.ServeOnOriginErrorSet = true
	}
	if layer.Stale.MaxStale.Set {
		cfg.Stale.MaxStaleSet = true
	}
	if layer.Stale.Allow500.Set {
		cfg.Stale.Allow500Set = true
	}
	if layer.Admin.Enabled.Set {
		cfg.Admin.EnabledSet = true
	}
	if layer.Observability.Metrics.Set {
		cfg.MetricsSet = true
	}
	if layer.Observability.XCacheHeader.Set {
		cfg.XCacheHeaderSet = true
	}
	if layer.Logging.Level.Set {
		cfg.Logging.LevelSet = true
	}
	if layer.Logging.Output.Set {
		cfg.Logging.OutputSet = true
	}
	if layer.Logging.File.Set {
		cfg.Logging.FileSet = true
	}
	if layer.Logging.Format.Set {
		cfg.Logging.FormatSet = true
	}
	return nil
}

func applyValue(cv, lv reflect.Value, path string) error {
	if isOptionalType(lv.Type()) {
		value := lv.Field(1)
		if !lv.Field(0).Bool() {
			return nil
		}
		if cv.Type() == value.Type() {
			cv.Set(value)
			return nil
		}
		if cv.Type().ConvertibleTo(value.Type()) {
			cv.Set(value.Convert(cv.Type()))
			return nil
		}
		return fmt.Errorf("%s: layer field type %s does not match config field type %s", path, value.Type(), cv.Type())
	}
	switch lv.Kind() {
	case reflect.Struct:
		if leafStructs[lv.Type()] {
			if cv.Type() != lv.Type() {
				return fmt.Errorf("%s: layer field type %s does not match config field type %s", path, lv.Type(), cv.Type())
			}
			cv.Set(lv)
			return nil
		}
		ct := cv.Type()
		for i := 0; i < lv.NumField(); i++ {
			name := lv.Type().Field(i).Name
			// The layer nests observability fields to match the YAML
			// schema; Config holds them flat on the parent struct.
			if name == "Observability" {
				if err := applyValue(cv, lv.Field(i), path); err != nil {
					return err
				}
				continue
			}
			cf, ok := ct.FieldByName(name)
			if !ok {
				return fmt.Errorf("%s: field %s exists only in ConfigLayer (field drift)", path, name)
			}
			if err := applyValue(cv.FieldByIndex(cf.Index), lv.Field(i), path+"."+name); err != nil {
				return err
			}
		}
		return nil
	default:
		if cv.Type() != lv.Type() {
			return fmt.Errorf("%s: layer field type %s does not match config field type %s", path, lv.Type(), cv.Type())
		}
		cv.Set(lv)
		return nil
	}
}

var leafStructs = map[reflect.Type]bool{
	reflect.TypeOf(Rate{}): true,
}

func isOptionalType(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && t.NumField() == 2 &&
		t.Field(0).Name == "Set" && t.Field(0).Type.Kind() == reflect.Bool &&
		t.Field(1).Name == "Value"
}

// ParseYAMLLayer parses a standalone cache YAML document into a layer.
// Only the `cache` subtree is interpreted; other top-level keys belong to
// the surrounding config and are ignored. An empty file is an empty layer.
func ParseYAMLLayer(data []byte) (ConfigLayer, error) {
	var layer ConfigLayer
	if isEmptyCacheYAML(data) {
		return layer, nil
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return layer, fmt.Errorf("CFG-007: invalid YAML config: %w", err)
	}
	node := &root
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			return layer, nil
		}
		node = node.Content[0]
	}
	if node.Kind != yaml.MappingNode {
		return layer, fmt.Errorf("CFG-007: cache config document must be a mapping")
	}
	var cacheNode *yaml.Node
	caches := 0
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == "cache" {
			caches++
			cacheNode = node.Content[i+1]
		}
	}
	if caches > 1 {
		return layer, fmt.Errorf("CFG-007: duplicate top-level `cache` key")
	}
	if cacheNode == nil {
		return layer, nil
	}
	return parseCacheNodeLayer(cacheNode)
}

// ParseStandaloneFileLayer is the strict entry for a standalone cache YAML
// file (CLOUDFLARED_CACHE_CONFIG / --cache-config). It enforces the size
// limit, empty-content semantics, document classification, the top-level key
// whitelist and duplicate-cache check, then decodes the cache subtree through
// the shared node-to-layer path (CFG6-13, CFG-006 §5.2.1).
func ParseStandaloneFileLayer(data []byte) (ConfigLayer, error) {
	var empty ConfigLayer
	if len(data) > maxRulesBytes {
		return empty, fmt.Errorf("CFG-008: YAML config is %d bytes, limit is %d", len(data), maxRulesBytes)
	}
	if isEmptyCacheYAML(data) {
		return empty, nil
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return empty, fmt.Errorf("CFG-007: invalid YAML config: %w", err)
	}
	node := &root
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			return empty, nil
		}
		node = node.Content[0]
	}
	if node.Kind == 0 {
		return empty, fmt.Errorf("CFG-007: invalid YAML config: no document")
	}
	// A null document root (`---`, `# c` + `---`, `---` + `...`) is an empty
	// document and short-circuits before any node decoding.
	if node.Kind == yaml.ScalarNode && node.Tag == "!!null" {
		return empty, nil
	}
	if node.Kind != yaml.MappingNode {
		return empty, fmt.Errorf("CFG-007: cache config document must be a mapping")
	}
	var cacheNode *yaml.Node
	caches := 0
	for i := 0; i+1 < len(node.Content); i += 2 {
		key := node.Content[i]
		if key.Tag != "!!str" {
			return empty, fmt.Errorf("CFG-007: top-level keys must be strings")
		}
		if key.Value != "cache" {
			return empty, fmt.Errorf("CFG-007: unknown top-level key %q; only `cache` is allowed", key.Value)
		}
		caches++
		cacheNode = node.Content[i+1]
	}
	if caches > 1 {
		return empty, fmt.Errorf("CFG-007: duplicate top-level `cache` key")
	}
	if cacheNode == nil {
		return empty, nil
	}
	return parseCacheNodeLayer(cacheNode)
}

// parseCacheNodeLayer validates, marshals and strictly decodes a cache config
// subtree node into a layer. Shared by ParseYAMLLayer and
// ParseStandaloneFileLayer: the node walk rejects aliases/null/duplicates
// before marshalling, and only validated nodes may be marshalled.
func parseCacheNodeLayer(cacheNode *yaml.Node) (ConfigLayer, error) {
	var layer ConfigLayer
	if err := validateCacheNode(cacheNode, "cache"); err != nil {
		return layer, fmt.Errorf("CFG-005: %w", err)
	}
	blob, err := yaml.Marshal(cacheNode)
	if err != nil {
		return layer, fmt.Errorf("CFG-007: %w", err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(blob))
	dec.KnownFields(true)
	if err := dec.Decode(&layer); err != nil {
		return layer, fmt.Errorf("CFG-007: invalid YAML config: %w", err)
	}
	return layer, nil
}

// validateCacheNode enforces, for the whole cache config subtree:
// canonical lowercase keys, no duplicate keys, no null values (including
// list elements and keys with no value), and no anchors/aliases.
func validateCacheNode(n *yaml.Node, path string) error {
	switch n.Kind {
	case yaml.DocumentNode:
		for _, c := range n.Content {
			if err := validateCacheNode(c, path); err != nil {
				return err
			}
		}
		return nil
	case yaml.MappingNode:
		seen := map[string]bool{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if k.Tag != "!!str" {
				return fmt.Errorf("%s: mapping keys must be strings", path)
			}
			key := k.Value
			if key != "" && key != trimLower(key) {
				return fmt.Errorf("%s: key %q must use the canonical lowercase name", path, key)
			}
			if seen[key] {
				return fmt.Errorf("%s: duplicate key %q", path, key)
			}
			seen[key] = true
			if err := validateCacheNode(v, path+"."+key); err != nil {
				return err
			}
		}
		return nil
	case yaml.SequenceNode:
		for i, item := range n.Content {
			if err := validateCacheNode(item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
		return nil
	case yaml.AliasNode:
		return fmt.Errorf("%s: aliases/anchors are not allowed in cache config", path)
	default:
		if n.Tag == "!!null" {
			return fmt.Errorf("%s: null is not allowed; omit the field to inherit", path)
		}
		return nil
	}
}

func trimLower(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		out = append(out, c)
	}
	return string(out)
}
