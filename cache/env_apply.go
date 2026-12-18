package cache

// Explicit-setting variants of the env parsing helpers (D55/PD-07): they parse
// the value exactly like applyBool/applyDuration but also record that the user
// set the key, so an explicit value equal to the default still counts as a
// request for a not-yet-implemented feature.

import (
	"strconv"
	"time"
)

// applyBoolSet is applyBool plus an explicit-setting marker.
func applyBoolSet(get func(string) (string, bool), key string, dst, set *bool, addErr func(string, ...any)) {
	v, ok := get(key)
	if !ok {
		return
	}
	*set = true
	b, err := strconv.ParseBool(v)
	if err != nil {
		addErr("CFG-005: %s: %v", key, err)
		return
	}
	*dst = b
}

// applyDurationSet is applyDuration plus an explicit-setting marker.
func applyDurationSet(get func(string) (string, bool), key string, dst *time.Duration, set *bool, addErr func(string, ...any)) {
	v, ok := get(key)
	if !ok {
		return
	}
	*set = true
	d, err := ParseDuration(v)
	if err != nil {
		addErr("CFG-005: %s: %v", key, err)
		return
	}
	*dst = d
}
