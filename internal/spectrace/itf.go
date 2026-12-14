// Package spectrace loads and decodes Quint traces in the Informal Trace Format (ITF).
package spectrace

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
)

var (
	// ErrInvalidITF reports a malformed ITF value or trace file.
	ErrInvalidITF = errors.New("invalid ITF value")
	// ErrNoTraces reports that no ITF trace files were found in a directory.
	ErrNoTraces = errors.New("no ITF trace files found")
)

// Trace is a decoded Quint ITF trace file.
type Trace struct {
	Path   string
	Vars   []string
	States []State
}

// State is a single state in an ITF trace.
type State struct {
	Index  int
	Values map[string]any
}

// LoadFile reads and decodes a single ITF JSON file.
func LoadFile(path string) (*Trace, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading trace %s: %w", path, err)
	}

	var raw struct {
		Vars   []string         `json:"vars"`
		States []map[string]any `json:"states"`
	}

	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decoding trace %s: %w", path, err)
	}

	if len(raw.States) == 0 {
		return nil, fmt.Errorf("%w: trace %s has no states", ErrInvalidITF, path)
	}

	states := make([]State, 0, len(raw.States))

	for idx, rawState := range raw.States {
		stateIdx := idx

		if meta, ok := rawState["#meta"].(map[string]any); ok {
			if num, ok := meta["index"].(float64); ok {
				stateIdx = int(num)
			}
		}

		vals := make(map[string]any, len(rawState))
		for k, v := range rawState {
			if k == "#meta" {
				continue
			}

			vals[k] = v
		}

		states = append(states, State{
			Index:  stateIdx,
			Values: vals,
		})
	}

	return &Trace{
		Path:   path,
		Vars:   raw.Vars,
		States: states,
	}, nil
}

// LoadDir loads every *.itf.json file in dir, sorted by filename.
func LoadDir(dir string) ([]*Trace, error) {
	matches, err := filepath.Glob(filepath.Join(dir, "*.itf.json"))
	if err != nil {
		return nil, fmt.Errorf("listing traces in %s: %w", dir, err)
	}

	if len(matches) == 0 {
		return nil, fmt.Errorf("%s: %w", dir, ErrNoTraces)
	}

	sort.Strings(matches)

	traces := make([]*Trace, 0, len(matches))

	for _, match := range matches {
		trace, err := LoadFile(match)
		if err != nil {
			return nil, err
		}

		traces = append(traces, trace)
	}

	return traces, nil
}

// String decodes an ITF string value.
func String(val any) (string, error) {
	str, ok := val.(string)
	if !ok {
		return "", fmt.Errorf("%w: expected string, got %T", ErrInvalidITF, val)
	}

	return str, nil
}

// Bool decodes an ITF boolean value.
func Bool(val any) (bool, error) {
	b, ok := val.(bool)
	if !ok {
		return false, fmt.Errorf("%w: expected bool, got %T", ErrInvalidITF, val)
	}

	return b, nil
}

// Int decodes an ITF integer value (encoded either as {"#bigint": "..."} or a JSON number).
func Int(val any) (int, error) {
	switch typed := val.(type) {
	case float64:
		return int(typed), nil
	case map[string]any:
		raw, ok := typed["#bigint"].(string)
		if !ok {
			return 0, fmt.Errorf("%w: expected #bigint string, got %v", ErrInvalidITF, val)
		}

		parsed, err := strconv.Atoi(raw)
		if err != nil {
			return 0, fmt.Errorf("%w: parsing #bigint %q: %w", ErrInvalidITF, raw, err)
		}

		return parsed, nil
	default:
		return 0, fmt.Errorf("%w: expected int, got %T", ErrInvalidITF, val)
	}
}

// Record decodes an ITF record (JSON object).
func Record(val any) (map[string]any, error) {
	rec, ok := val.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: expected record, got %T", ErrInvalidITF, val)
	}

	return rec, nil
}

// Map decodes an ITF map ({"#map": [[k, v], ...]}) with string keys.
func Map(val any) (map[string]any, error) {
	obj, ok := val.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: expected map object, got %T", ErrInvalidITF, val)
	}

	entries, ok := obj["#map"].([]any)
	if !ok {
		return nil, fmt.Errorf("%w: expected #map array, got %v", ErrInvalidITF, val)
	}

	result := make(map[string]any, len(entries))

	for _, entry := range entries {
		pair, ok := entry.([]any)
		if !ok || len(pair) != 2 {
			return nil, fmt.Errorf("%w: expected 2-element map pair, got %v", ErrInvalidITF, entry)
		}

		key, err := String(pair[0])
		if err != nil {
			return nil, err
		}

		result[key] = pair[1]
	}

	return result, nil
}

// StringSet decodes an ITF set of strings ({"#set": ["a", "b"]}).
func StringSet(val any) (map[string]bool, error) {
	obj, ok := val.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: expected set object, got %T", ErrInvalidITF, val)
	}

	elems, ok := obj["#set"].([]any)
	if !ok {
		return nil, fmt.Errorf("%w: expected #set array, got %v", ErrInvalidITF, val)
	}

	result := make(map[string]bool, len(elems))

	for _, elem := range elems {
		str, err := String(elem)
		if err != nil {
			return nil, err
		}

		result[str] = true
	}

	return result, nil
}

// Tag decodes a Quint sum-type / tagged union value ({"tag": "...", "value": ...}).
func Tag(val any) (string, any, error) {
	rec, err := Record(val)
	if err != nil {
		return "", nil, err
	}

	tag, err := String(rec["tag"])
	if err != nil {
		return "", nil, err
	}

	return tag, rec["value"], nil
}

// Tuple decodes an ITF tuple ({"#tup": [...]}) into its slice of elements.
func Tuple(val any) ([]any, error) {
	obj, ok := val.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: expected tuple object, got %T", ErrInvalidITF, val)
	}

	elems, ok := obj["#tup"].([]any)
	if !ok {
		return nil, fmt.Errorf("%w: expected #tup array, got %v", ErrInvalidITF, val)
	}

	return elems, nil
}
