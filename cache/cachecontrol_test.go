package cache

import "testing"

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
