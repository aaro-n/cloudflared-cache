package cache

import (
	"reflect"
	"testing"
)

func TestParseCacheControlPolicy(t *testing.T) {
	ptr := func(v int64) *int64 { return &v }
	cases := []struct {
		name   string
		values []string
		want   cacheControlPolicy
		err    bool
	}{
		{"empty", nil, cacheControlPolicy{}, false},
		{"no-store", []string{"no-store"}, cacheControlPolicy{NoStore: true}, false},
		{"no-cache", []string{"no-cache"}, cacheControlPolicy{NoCache: true}, false},
		{"private", []string{"private"}, cacheControlPolicy{Private: true}, false},
		{"public", []string{"public"}, cacheControlPolicy{Public: true}, false},
		{"validators", []string{"must-revalidate, proxy-revalidate, immutable"}, cacheControlPolicy{
			MustRevalidate: true, ProxyRevalidate: true, Immutable: true,
		}, false},
		{"max-age", []string{"max-age=60"}, cacheControlPolicy{MaxAge: ptr(60)}, false},
		{"s-maxage", []string{"s-maxage=30"}, cacheControlPolicy{SMaxAge: ptr(30)}, false},
		{"multi line", []string{"no-store", "private"}, cacheControlPolicy{NoStore: true, Private: true}, false},
		{"qualified", []string{`private="f", no-cache="set-cookie"`}, cacheControlPolicy{Private: true, NoCache: true}, false},
		{"quoted comma", []string{`private="a,b"`}, cacheControlPolicy{Private: true}, false},
		{"escaped quote", []string{`private="a\"b"`}, cacheControlPolicy{Private: true}, false},
		{"empty elements", []string{" , no-store, , "}, cacheControlPolicy{NoStore: true}, false},
		{"unknown ignored", []string{"stale-while-revalidate=60, no-store"}, cacheControlPolicy{NoStore: true}, false},
		{"duplicate same", []string{"max-age=60, max-age=60"}, cacheControlPolicy{MaxAge: ptr(60)}, false},
		{"leading zero same", []string{"max-age=060, max-age=60"}, cacheControlPolicy{MaxAge: ptr(60)}, false},
		{"no-store with arg", []string{"no-store=1"}, cacheControlPolicy{}, true},
		{"quoted no-store", []string{`no-store="x"`}, cacheControlPolicy{}, true},
		{"unquoted private list", []string{"private=f"}, cacheControlPolicy{}, true},
		{"unquoted no-cache list", []string{"no-cache=f"}, cacheControlPolicy{}, true},
		{"public with arg", []string{"public=1"}, cacheControlPolicy{}, true},
		{"must-revalidate with arg", []string{"must-revalidate=1"}, cacheControlPolicy{}, true},
		{"missing max-age", []string{"max-age"}, cacheControlPolicy{}, true},
		{"missing max-age value", []string{"max-age="}, cacheControlPolicy{}, true},
		{"quoted max-age", []string{`max-age="60"`}, cacheControlPolicy{}, true},
		{"negative max-age", []string{"max-age=-1"}, cacheControlPolicy{}, true},
		{"fractional max-age", []string{"max-age=1.5"}, cacheControlPolicy{}, true},
		{"non-numeric max-age", []string{"max-age=abc"}, cacheControlPolicy{}, true},
		{"overflow max-age", []string{"max-age=9223372036854775808"}, cacheControlPolicy{}, true},
		{"conflicting max-age", []string{"max-age=60, max-age=61"}, cacheControlPolicy{}, true},
		{"unterminated quote", []string{`private="abc`}, cacheControlPolicy{}, true},
		{"invalid name", []string{"no@store"}, cacheControlPolicy{}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseCacheControlPolicy(tc.values)
			if tc.err {
				if err == nil {
					t.Fatalf("want error, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestParseCacheControl(t *testing.T) {
	cases := []struct {
		name   string
		values []string
		want   cacheControl
		err    bool
	}{
		{"empty", nil, cacheControl{}, false},
		{"empty line", []string{""}, cacheControl{}, false},
		{"no-store", []string{"no-store"}, cacheControl{NoStore: true}, false},
		{"private", []string{"private"}, cacheControl{Private: true}, false},
		{"both mixed case", []string{"No-Store, PRIVATE"}, cacheControl{NoStore: true, Private: true}, false},
		{"multi line", []string{"no-store", "private"}, cacheControl{NoStore: true, Private: true}, false},
		{"unknown ignored", []string{"max-age=60, public"}, cacheControl{}, false},
		{"private quoted value", []string{`private="Set-Cookie"`}, cacheControl{Private: true}, false},
		{"private quoted comma", []string{`private="a,b"`}, cacheControl{Private: true}, false},
		{"private escaped quote", []string{`private="a\"b"`}, cacheControl{Private: true}, false},
		{"spaces and empty elements", []string{" no-store , , private "}, cacheControl{NoStore: true, Private: true}, false},
		{"quoted value in one line, flag in another", []string{`private="a,b"`, "no-store"}, cacheControl{NoStore: true, Private: true}, false},
		{"no-store with argument", []string{"no-store=foo"}, cacheControl{}, true},
		{"quoted no-store argument", []string{`no-store="x"`}, cacheControl{}, true},
		{"missing value", []string{"max-age="}, cacheControl{}, true},
		{"unterminated quote", []string{`private="abc`}, cacheControl{}, true},
		{"unexpected token", []string{"no-store private"}, cacheControl{}, true},
		{"invalid name char", []string{"no@store"}, cacheControl{}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseCacheControl(tc.values)
			if tc.err {
				if err == nil {
					t.Fatalf("want error, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
