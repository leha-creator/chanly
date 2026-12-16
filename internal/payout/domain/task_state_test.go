package domain

import "testing"

func TestNextTaskActionActPolicy(t *testing.T) {
	yes, no := true, false
	for _, c := range []struct {
		status   string
		required *bool
		want     string
	}{
		{"inwork", &yes, ""}, {"accepting", &yes, "sign_act"},
		{"inwork", &no, "complete"}, {"accepting", &no, "complete"},
		{"inwork", nil, ""}, {"accepting", nil, ""}, {"completed", &yes, "pay"},
	} {
		if got := NextTaskAction(ProviderTask{Status: c.status, ActRequired: c.required}); got != c.want {
			t.Errorf("%s: got %q want %q", c.status, got, c.want)
		}
	}
}
