package config

import "testing"

func TestInvalidFields(t *testing.T) {
	for _, tc := range []struct{ json, want string }{
		{`{"ROOT":"root"}`, `unknown setting "ROOT"`},
		{`{"listen":null}`, "listen must be a string"},
		{`{"listen":""}`, "listen must not be empty"},
		{`{"root":{}, "authorized_keys":"keys", "host_key":"key"}`, "root must be a string"},
		{`{"root":""}`, "root is required"},
	} {
		if _, err := load([]byte(tc.json), "."); err == nil || err.Error() != tc.want {
			t.Errorf("load(%s) = %v, want %q", tc.json, err, tc.want)
		}
	}
}
