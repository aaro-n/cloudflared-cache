package cache

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// ParseByteSize parses sizes such as "1024", "64MiB", "2GiB", "1.5GB".
// Binary suffixes use 1024; decimal suffixes use 1000.
func ParseByteSize(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty size")
	}
	i := 0
	for i < len(s) {
		c := s[i]
		if c == '+' || c == '-' || c == '.' || (c >= '0' && c <= '9') {
			i++
			continue
		}
		break
	}
	num, unit := s[:i], strings.ToLower(strings.TrimSpace(s[i:]))
	if num == "" {
		return 0, fmt.Errorf("invalid size %q", s)
	}
	v, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid size %q: %w", s, err)
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("invalid size %q", s)
	}
	var mult float64
	switch unit {
	case "", "b":
		mult = 1
	case "k", "kb":
		mult = 1e3
	case "ki", "kib":
		mult = 1 << 10
	case "m", "mb":
		mult = 1e6
	case "mi", "mib":
		mult = 1 << 20
	case "g", "gb":
		mult = 1e9
	case "gi", "gib":
		mult = 1 << 30
	case "t", "tb":
		mult = 1e12
	case "ti", "tib":
		mult = 1 << 40
	default:
		return 0, fmt.Errorf("invalid size unit %q in %q", unit, s)
	}
	res := v * mult
	if math.IsNaN(res) || math.IsInf(res, 0) || res < 0 || res >= math.MaxInt64 {
		return 0, fmt.Errorf("size out of range: %q", s)
	}
	return int64(res), nil
}

// ParseDuration parses Go durations and additionally accepts "d" (day) and
// "w" (week) suffixes, e.g. "1d", "2w".
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	lower := strings.ToLower(s)
	if strings.HasSuffix(lower, "d") || strings.HasSuffix(lower, "w") {
		unit := 24 * time.Hour
		if strings.HasSuffix(lower, "w") {
			unit = 7 * 24 * time.Hour
		}
		num := strings.TrimSpace(s[:len(s)-1])
		v, err := strconv.ParseFloat(num, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q: %w", s, err)
		}
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		total := v * float64(unit)
		if total >= math.MaxInt64 {
			return 0, fmt.Errorf("duration out of range: %q", s)
		}
		return time.Duration(total), nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q: %w", s, err)
	}
	if d < 0 {
		return 0, fmt.Errorf("negative duration %q", s)
	}
	return d, nil
}

// Rate is a count per time window, e.g. 2/min.
type Rate struct {
	Count int
	Per   time.Duration
}

// ParseRate parses rates such as "2/min", "10/hour", "1/s".
func ParseRate(s string) (Rate, error) {
	s = strings.TrimSpace(s)
	parts := strings.SplitN(s, "/", 2)
	if len(parts) != 2 {
		return Rate{}, fmt.Errorf("invalid rate %q: want N/unit", s)
	}
	n, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || n <= 0 {
		return Rate{}, fmt.Errorf("invalid rate count in %q", s)
	}
	per, err := parseRatePeriod(parts[1])
	if err != nil || per <= 0 {
		return Rate{}, fmt.Errorf("invalid rate period in %q", s)
	}
	return Rate{Count: n, Per: per}, nil
}

func parseRatePeriod(s string) (time.Duration, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "s", "sec", "second":
		return time.Second, nil
	case "m", "min", "minute":
		return time.Minute, nil
	case "h", "hour":
		return time.Hour, nil
	case "d", "day":
		return 24 * time.Hour, nil
	}
	return ParseDuration(s)
}

func (r Rate) Zero() bool { return r.Count == 0 || r.Per == 0 }

// UnmarshalYAML parses "2/min" style rates for config-layer decoding.
func (r *Rate) UnmarshalYAML(node *yaml.Node) error {
	var s string
	if err := node.Decode(&s); err != nil {
		return err
	}
	v, err := ParseRate(s)
	if err != nil {
		return err
	}
	*r = v
	return nil
}
