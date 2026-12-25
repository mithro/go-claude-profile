package layers

import (
	"strings"
	"testing"
)

func TestCheckGlobal(t *testing.T) {
	ok := `{"mcpServers":{"p":{"type":"http"},"q":null},"theme":"dark","autoUpdates":false,"n":1,"gone":null}`
	if err := CheckGlobal(object(ok)); err != nil {
		t.Errorf("CheckGlobal(%s) = %v", ok, err)
	}
	for _, tc := range []struct{ json, key string }{
		{`{"projects":{}}`, "projects"},
		{`{"oauthAccount":{}}`, "oauthAccount"},
		{`{"userID":"u"}`, "userID"},
		{`{"hasCompletedOnboarding":true}`, "hasCompletedOnboarding"},
		{`{"lastOnboardingVersion":"1"}`, "lastOnboardingVersion"},
		{`{"projects":null}`, "projects"},
		{`{"tipsHistory":{}}`, "tipsHistory"},
		{`{"list":[]}`, "list"},
		{`{"mcpServers":{"p":"x"}}`, "mcpServers.p"},
		{`{"mcpServers":[]}`, "mcpServers"},
		{`{"mcpServers":null}`, "mcpServers"},
		// The first in key order is the one named.
		{`{"userID":"u","list":[]}`, "list"},
	} {
		err := CheckGlobal(object(tc.json))
		if err == nil || !strings.HasPrefix(err.Error(), tc.key+": ") {
			t.Errorf("CheckGlobal(%s) = %v, want one naming %s", tc.json, err, tc.key)
		}
	}
}
