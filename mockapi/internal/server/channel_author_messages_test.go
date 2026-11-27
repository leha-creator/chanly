package server_test

import (
	"maxim/mockapi/internal/seed"
	"strings"
	"testing"
)

func TestChannelAuthorMessages(t *testing.T) {
	e := newEnv(t)
	path := "/admin/channels/" + seed.ID(105).String()
	c := e.client(mod)
	r := e.do(c, "GET", path+"/contact-methods", nil, "")
	if r.status != 200 || strings.TrimSpace(string(r.body)) != `{"items":[{"method":"email"}]}` {
		t.Fatal(string(r.body))
	}
	post := func(method, text string) response {
		return e.doH(c, "POST", path+"/messages", map[string]string{"method": method, "text": text}, "", idem("contact-test"))
	}
	if r := post("max_bot", "hello"); r.status != 409 {
		t.Fatal(r.status)
	}
	for range 2 {
		if r := post("email", "hello"); r.status != 202 {
			t.Fatal(r.status, string(r.body))
		}
	}
	if r := post("email", "other"); r.status != 409 {
		t.Fatal(r.status)
	}
	if r := e.do(e.client(blg), "GET", path+"/contact-methods", nil, ""); r.status != 403 {
		t.Fatal(r.status)
	}
}
