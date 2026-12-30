package max

import "testing"

func TestPostURL(t *testing.T) {
	const chatID = -71135362329198
	const mid = "mid.ffffbf4d81ff559201a29781e2155020"
	const publicURL = "https://max.ru/example/AaKXgeIVUCA"
	for _, tc := range []struct {
		name string
		mid  string
		url  string
		want string
	}{
		{"private", mid, "", "https://max.ru/c/-71135362329198/AaKXgeIVUCA"},
		{"url-safe alphabet", "mid.ffffbf4d81ff5592fbffffffffffffff", "", "https://max.ru/c/-71135362329198/-_________8"},
		{"prefer MAX", mid, publicURL, publicURL},
		{"unknown format with URL", "mid.3", publicURL, publicURL},
		{"wrong channel", "mid.ffffbf4d81ff559301a29781e2155020", "", ""},
		{"wrong prefix", "msg.ffffbf4d81ff559201a29781e2155020", "", ""},
		{"short", "mid.01a29781e2155020", "", ""},
		{"invalid hex", "mid.ffffbf4d81ff559201a29781e215502x", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := wireMessage{URL: tc.url}
			m.Body.MID = tc.mid
			if got := m.postURL(chatID); got != tc.want {
				t.Fatalf("postURL = %q, want %q", got, tc.want)
			}
		})
	}
}
