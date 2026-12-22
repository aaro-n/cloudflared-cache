package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"unicode/utf8"
)

// checkStrictJSONObject rejects invalid UTF-8, duplicate object keys (at any
// nesting depth), null literals, non-object top-level values, and trailing data.
func checkStrictJSONObject(data []byte) error {
	if !utf8.Valid(data) {
		return errors.New("JSON is not valid UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("parse JSON: %w", err)
	}
	d, ok := tok.(json.Delim)
	if !ok || d != '{' {
		return errors.New("JSON top-level value must be an object")
	}
	if err := scanJSONObject(dec); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("JSON has trailing data")
	}
	return nil
}

func scanJSONValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("parse JSON: %w", err)
	}
	if tok == nil {
		return errors.New("JSON null is not allowed")
	}
	d, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch d {
	case '{':
		return scanJSONObject(dec)
	case '[':
		return scanJSONArray(dec)
	default:
		return fmt.Errorf("unexpected JSON delimiter %q", d)
	}
}

func scanJSONObject(dec *json.Decoder) error {
	seen := map[string]bool{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return fmt.Errorf("parse JSON: %w", err)
		}
		k, ok := kt.(string)
		if !ok {
			return errors.New("invalid JSON object key")
		}
		if seen[k] {
			return fmt.Errorf("duplicate JSON key %q", k)
		}
		seen[k] = true
		if err := scanJSONValue(dec); err != nil {
			return err
		}
	}
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("parse JSON: %w", err)
	}
	if tok != json.Delim('}') {
		return errors.New("invalid JSON object terminator")
	}
	return nil
}

func scanJSONArray(dec *json.Decoder) error {
	for dec.More() {
		if err := scanJSONValue(dec); err != nil {
			return err
		}
	}
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("parse JSON: %w", err)
	}
	if tok != json.Delim(']') {
		return errors.New("invalid JSON array terminator")
	}
	return nil
}

func checkJSONKeys(v any, allowed map[string]bool) error {
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			if !allowed[k] {
				return fmt.Errorf("non-canonical or unknown JSON field %q", k)
			}
			if k == "labels" && allowed["labels"] {
				continue
			}
			if err := checkJSONKeys(child, allowed); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range x {
			if err := checkJSONKeys(child, allowed); err != nil {
				return err
			}
		}
	}
	return nil
}

// decodeStrict validates strict JSON shape, rejects unknown/case-aliased keys,
// and decodes into out without allowing unknown struct fields.
func decodeStrict(data []byte, allowed map[string]bool, out any) error {
	if err := checkStrictJSONObject(data); err != nil {
		return err
	}
	var generic any
	if err := json.Unmarshal(data, &generic); err != nil {
		return fmt.Errorf("parse JSON: %w", err)
	}
	if err := checkJSONKeys(generic, allowed); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("decode JSON: %w", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("JSON has trailing data")
	}
	return nil
}

func readStrictFile(path string, allowed map[string]bool, out any) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if err := decodeStrict(data, allowed, out); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return data, nil
}

func collectJSONKeys(v any) map[string]bool {
	set := map[string]bool{}
	var walk func(reflect.Type)
	walk = func(t reflect.Type) {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct {
			return
		}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			tag := strings.Split(f.Tag.Get("json"), ",")[0]
			if tag != "" && tag != "-" {
				set[tag] = true
				walk(f.Type)
			}
		}
	}
	walk(reflect.TypeOf(v))
	return set
}
