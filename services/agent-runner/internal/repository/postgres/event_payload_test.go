package postgres

import "testing"

func TestJSONBSafeEventPayload(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"no nul", `{"text":"plain"}`, `{"text":"plain"}`},
		{"nul escape", `{"text":"a\u0000b"}`, `{"text":"a\uFFFDb"}`},
		{"two nul escapes", `{"a":"\u0000","b":"x\u0000"}`, `{"a":"\uFFFD","b":"x\uFFFD"}`},
		{"escaped backslash is text", `{"text":"a\\u0000b"}`, `{"text":"a\\u0000b"}`},
		{"other control escape kept", `{"text":"a\u0001b"}`, `{"text":"a\u0001b"}`},
		{"nul escape at end", `{"text":"a\u0000"}`, `{"text":"a\uFFFD"}`},
	}
	for _, c := range cases {
		if got := string(jsonbSafeEventPayload([]byte(c.in))); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}
