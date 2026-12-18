package cache

// Main-config cache node parsing (CFG-006 §4.2, CFG6-01/02).
//
// The main config captures the raw `cache:` value node so the cache layer can
// validate the original structure (null, non-mapping, alias, merge key,
// duplicate keys) before any Marshal.

import "gopkg.in/yaml.v3"

// ParseYAMLNodeLayer parses the main-config `cache:` value node into a layer.
// A nil node or a zero node (Kind == 0, field absent) yields an empty layer and
// no error. Every other node goes through parseCacheNodeLayer
// (validateCacheNode -> yaml.Marshal -> KnownFields(true)), so it shares the
// standalone layer's validation and error contract.
func ParseYAMLNodeLayer(node *yaml.Node) (ConfigLayer, error) {
	var empty ConfigLayer
	if node == nil || node.Kind == 0 {
		return empty, nil
	}
	return parseCacheNodeLayer(node)
}
