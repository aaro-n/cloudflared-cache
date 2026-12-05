package cache

import (
	"testing"
	"time"
)

func TestParseByteSize(t *testing.T) {
	tests := []struct {
		in      string
		want    int64
		wantErr bool
	}{
		{"1024", 1024, false},
		{"1KiB", 1 << 10, false},
		{"2GiB", 2 << 30, false},
		{"64MiB", 64 << 20, false},
		{"1.5GB", 1500000000, false},
		{"10kb", 10000, false},
		{"0", 0, false},
		{" 2GiB ", 2 << 30, false},
		{"", 0, true},
		{"abc", 0, true},
		{"1XiB", 0, true},
		{"-1MiB", 0, true},
		{"9223372036854775807", 0, true},
		{"999999999999999999999999", 0, true},
	}
	for _, tt := range tests {
		got, err := ParseByteSize(tt.in)
		if (err != nil) != tt.wantErr {
			t.Fatalf("ParseByteSize(%q) err=%v wantErr=%v", tt.in, err, tt.wantErr)
		}
		if !tt.wantErr && got != tt.want {
			t.Fatalf("ParseByteSize(%q)=%d want %d", tt.in, got, tt.want)
		}
	}
}

func TestParseDuration(t *testing.T) {
	tests := []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{"30s", 30 * time.Second, false},
		{"5m", 5 * time.Minute, false},
		{"1h", time.Hour, false},
		{"24h", 24 * time.Hour, false},
		{"1d", 24 * time.Hour, false},
		{"2w", 14 * 24 * time.Hour, false},
		{"", 0, true},
		{"nope", 0, true},
		{"-5s", 0, true},
		{"999999999999999999999d", 0, true},
	}
	for _, tt := range tests {
		got, err := ParseDuration(tt.in)
		if (err != nil) != tt.wantErr {
			t.Fatalf("ParseDuration(%q) err=%v wantErr=%v", tt.in, err, tt.wantErr)
		}
		if !tt.wantErr && got != tt.want {
			t.Fatalf("ParseDuration(%q)=%v want %v", tt.in, got, tt.want)
		}
	}
}

func TestParseRate(t *testing.T) {
	r, err := ParseRate("2/min")
	if err != nil || r.Count != 2 || r.Per != time.Minute {
		t.Fatalf("ParseRate(2/min)=%+v err=%v", r, err)
	}
	if _, err := ParseRate("bad"); err == nil {
		t.Fatal("expected error for bad rate")
	}
	if _, err := ParseRate("0/min"); err == nil {
		t.Fatal("expected error for zero count")
	}
	if _, err := ParseRate("1/nope"); err == nil {
		t.Fatal("expected error for bad period")
	}
}

func TestRateZero(t *testing.T) {
	if !(Rate{}).Zero() {
		t.Fatal("zero rate should be zero")
	}
	if (Rate{Count: 1, Per: time.Second}).Zero() {
		t.Fatal("non-zero rate should not be zero")
	}
}
