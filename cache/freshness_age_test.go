package cache

import (
	"net/http"
	"testing"
	"time"
)

func TestCurrentAge(t *testing.T) {
	base := freshnessInput{RequestTime: freshT0, ResponseTime: freshT1, Now: freshT2}

	tests := []struct {
		name        string
		headers     http.Header
		in          freshnessInput
		date        time.Time
		dateMissing bool
		want        time.Duration
	}{
		{
			name:        "no date or age: delay plus resident",
			in:          base,
			date:        freshT1,
			dateMissing: true,
			want:        10 * time.Second,
		},
		{
			name: "date older than response adds apparent age",
			headers: http.Header{
				"Date": {freshT1.Add(-5 * time.Second).Format(http.TimeFormat)},
			},
			in:   base,
			date: freshT1.Add(-5 * time.Second),
			want: 13 * time.Second, // apparent 5, corrected 2, resident 8
		},
		{
			name: "future date clamps apparent age to zero",
			headers: http.Header{
				"Date": {freshT1.Add(5 * time.Second).Format(http.TimeFormat)},
			},
			in:   base,
			date: freshT1.Add(5 * time.Second),
			want: 10 * time.Second,
		},
		{
			name:    "valid age is added to delay",
			headers: http.Header{"Age": {"30"}},
			in:      base,
			date:    freshT1,
			want:    40 * time.Second, // 30 + 2 + 8
		},
		{
			name:    "missing age is zero",
			headers: http.Header{},
			in:      base,
			date:    freshT1,
			want:    10 * time.Second,
		},
		{
			name:    "invalid age is ignored",
			headers: http.Header{"Age": {"abc"}},
			in:      base,
			date:    freshT1,
			want:    10 * time.Second,
		},
		{
			name:    "negative age is ignored",
			headers: http.Header{"Age": {"-5"}},
			in:      base,
			date:    freshT1,
			want:    10 * time.Second,
		},
		{
			name:    "list age uses first member",
			headers: http.Header{"Age": {"5, 6"}},
			in:      base,
			date:    freshT1,
			want:    15 * time.Second,
		},
		{
			name:    "multi line age uses first member",
			headers: http.Header{"Age": {"5", "6"}},
			in:      base,
			date:    freshT1,
			want:    15 * time.Second,
		},
		{
			name:    "first invalid age member is not repaired from later members",
			headers: http.Header{"Age": {"abc, 30"}},
			in:      base,
			date:    freshT1,
			want:    10 * time.Second,
		},
		{
			name:    "age overflow saturates",
			headers: http.Header{"Age": {"999999999999999999999999"}},
			in:      base,
			date:    freshT1,
			want:    time.Duration(maxDeltaSeconds) * time.Second,
		},
		{
			name:    "resident time zero at response time",
			headers: http.Header{},
			in:      freshnessInput{RequestTime: freshT0, ResponseTime: freshT1, Now: freshT1},
			date:    freshT1,
			want:    2 * time.Second,
		},
		{
			name:    "sub-second times floor to seconds",
			headers: http.Header{},
			in: freshnessInput{
				RequestTime:  freshT0,
				ResponseTime: freshT0.Add(500 * time.Millisecond),
				Now:          freshT0.Add(1500 * time.Millisecond),
			},
			date: freshT0.Add(500 * time.Millisecond),
			want: time.Second,
		},
		{
			name: "apparent age wins over smaller age value",
			headers: http.Header{
				"Date": {freshT1.Add(-100 * time.Second).Format(http.TimeFormat)},
				"Age":  {"30"},
			},
			in:   base,
			date: freshT1.Add(-100 * time.Second),
			want: 108 * time.Second, // apparent 100 + resident 8
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, seconds := currentAge(tc.headers, tc.in, tc.date, tc.dateMissing)
			if got != tc.want {
				t.Fatalf("age=%v want %v", got, tc.want)
			}
			if wantSeconds := int64(tc.want / time.Second); seconds != wantSeconds {
				t.Fatalf("ageSeconds=%d want %d", seconds, wantSeconds)
			}
		})
	}
}

func TestParseAgeSeconds(t *testing.T) {
	tests := []struct {
		name   string
		values []string
		want   int64
	}{
		{"missing", nil, 0},
		{"valid", []string{"30"}, 30},
		{"zero", []string{"0"}, 0},
		{"leading zero", []string{"030"}, 30},
		{"whitespace", []string{" 30 "}, 30},
		{"list", []string{"5, 6"}, 5},
		{"trailing invalid member", []string{"5, abc"}, 5},
		{"multiple field lines", []string{"5", "6"}, 5},
		{"first invalid", []string{"abc, 30"}, 0},
		{"first empty", []string{"", "30"}, 0},
		{"negative", []string{"-5"}, 0},
		{"plus", []string{"+5"}, 0},
		{"fraction", []string{"1.5"}, 0},
		{"empty", []string{""}, 0},
		{"max delta", []string{"2147483648"}, maxDeltaSeconds},
		{"above max", []string{"2147483649"}, maxDeltaSeconds},
		{"overflow", []string{"999999999999999999999999"}, maxDeltaSeconds},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var h http.Header
			if tc.values != nil {
				h = http.Header{"Age": tc.values}
			}
			if got := parseAgeSeconds(h); got != tc.want {
				t.Fatalf("age_value=%d want %d", got, tc.want)
			}
		})
	}
}
