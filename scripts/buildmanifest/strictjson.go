package main

import (
	"bytes"
	"encoding/json"
	"io"
)

var manifestJSONKeys = map[string]bool{
	"assembled_diff_sha256": true, "assembled_head": true, "base_image": true, "binary": true, "build": true, "build_dir": true, "build_id": true, "build_tree_exclusions": true,
	"build_tree_sha256": true, "buildvcs": true, "built_at": true, "cache_file_count": true, "cache_tree_sha256": true, "cgo_enabled": true, "commit": true, "digest": true,
	"files": true, "generated_at": true, "go_version": true, "go_version_output": true, "goamd64": true, "goarch": true, "goflags": true, "goos": true,
	"gotoolchain": true, "goversion": true, "gowork": true, "inputs": true, "ldflags": true, "lock_sha256": true, "manifest_state": true, "manifest_version": true,
	"name": true, "output": true, "patches": true, "platform": true, "project": true, "reference": true, "repository": true, "run_id": true,
	"series_file_sha256": true, "series_sha256": true, "sha256": true, "size": true, "tag": true, "target": true, "toolchain": true, "trimpath": true,
	"upstream": true, "version": true, "worktree_clean": true, "worktree_status_sha256": true,
}

func checkManifestJSON(data []byte) {
	dec := json.NewDecoder(bytes.NewReader(data))
	scanManifestJSONValue(dec)
	_, err := dec.Token()
	require(err == io.EOF, "parse manifest: trailing data")
}
func scanManifestJSONValue(dec *json.Decoder) {
	tok, err := dec.Token()
	require(err == nil, "parse manifest: %v", err)
	d, ok := tok.(json.Delim)
	if !ok {
		return
	}
	if d == '[' {
		for dec.More() {
			scanManifestJSONValue(dec)
		}
	} else {
		require(d == '{', "parse manifest: unexpected JSON delimiter %q", d)
		seen := map[string]bool{}
		for dec.More() {
			kt, err := dec.Token()
			require(err == nil, "parse manifest: %v", err)
			k, ok := kt.(string)
			require(ok && manifestJSONKeys[k], "parse manifest: non-canonical or unknown JSON field %q", k)
			require(!seen[k], "parse manifest: duplicate JSON key %q", k)
			seen[k] = true
			scanManifestJSONValue(dec)
		}
	}
	_, err = dec.Token()
	require(err == nil, "parse manifest: %v", err)
}
