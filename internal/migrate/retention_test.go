package migrate

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// policyStamp is the stamp Claude Code writes beside policy-limits.json for
// the policy of the organisation org.
func policyStamp(org string) string {
	sum := sha256.Sum256([]byte("org:" + strings.ToLower(org)))
	return `{"v":1,"identity":"` + hex.EncodeToString(sum[:]) + `","kind":"org","sha":"00","confirmed_at":1}`
}

func TestRetention(t *testing.T) {
	const ldr = `{"restrictions":{},"compliance_taints":["ldr"]}`
	const none = `{"restrictions":{},"compliance_taints":[]}`
	b := Owner{acctB, orgB}
	restricted := `,"restricted":["ldr"]`
	for _, tc := range []struct {
		name          string
		policy, stamp string // "" for no file
		there         string // a transcript of another session at the destination
		kind          string // the organisation's type
		login         Owner
		want          Retention
		sign          string // the file that says it, in the destination
	}{
		{"the organisation's policy names it", ldr, policyStamp(orgB), "", "claude_enterprise", b, RetentionLimited, "policy-limits.json"},
		{"among other things", `{"restrictions":{"allow_x":{"allowed":false}},"compliance_taints":["hipaa"," LDR"]}`, policyStamp(strings.ToUpper(orgB)), "", "claude_team", b, RetentionLimited, "policy-limits.json"},
		{"a policy with no stamp is the login's", ldr, "", "", "", b, RetentionLimited, "policy-limits.json"},
		{"the policy names none", none, policyStamp(orgB), "", "claude_enterprise", b, RetentionOrdinary, ""},
		{"a policy from before there were any", `{"restrictions":{}}`, policyStamp(orgB), "", "claude_enterprise", b, RetentionOrdinary, ""},
		{"the policy outweighs an old session", none, policyStamp(orgB), ownerLine(acctB, orgB, restricted, idB), "claude_enterprise", b, RetentionOrdinary, ""},
		{"another organisation's policy", ldr, policyStamp(orgA), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"another organisation's policy, at a personal login", ldr, policyStamp(orgA), "", "claude_max", b, RetentionOrdinary, ""},
		{"a stamp that cannot be read", ldr, "{", "", "claude_enterprise", b, RetentionUnknown, ""},
		{"a policy that cannot be read", "{", policyStamp(orgB), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"reasons that cannot be read", `{"compliance_taints":"ldr"}`, policyStamp(orgB), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"a session of the organisation is restricted", "", "", transcript + ownerLine(acctA, strings.ToUpper(orgB), restricted, idB) + transcript, "claude_enterprise", b, RetentionLimited, "projects/-other/" + idB + ".jsonl"},
		{"a session of another organisation is", "", "", ownerLine(acctA, orgA, restricted, idB), "claude_enterprise", b, RetentionUnknown, ""},
		{"a session of the organisation is not", "", "", ownerLine(acctB, orgB, "", idB), "claude_enterprise", b, RetentionUnknown, ""},
		{"nothing there", "", "", "", "claude_team", b, RetentionUnknown, ""},
		{"a login of no known type", "", "", "", "", b, RetentionUnknown, ""},
		{"a Pro login", "", "", "", "claude_pro", b, RetentionOrdinary, ""},
		{"a Max login", "", "", "", "claude_max", b, RetentionOrdinary, ""},
		{"a login that names no organisation", ldr, policyStamp(orgB), "", "", Owner{acctB, ""}, RetentionUnknown, ""},
		{"no login", ldr, "", "", "", Owner{}, RetentionUnknown, ""},
	} {
		for _, newID := range []string{"", "cccccccc-bbbb-cccc-dddd-eeeeeeeeeeee"} {
			t.Run(tc.name+" "+newID, func(t *testing.T) {
				src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
				tr := session(t, src)
				for name, body := range map[string]string{"policy-limits.json": tc.policy, "policy-limits.json.stamp.json": tc.stamp, "projects/-other/" + idB + ".jsonl": tc.there} {
					if body != "" {
						mkfile(t, filepath.Join(dst, name), body)
					}
				}
				if err := os.MkdirAll(dst, 0o755); err != nil {
					t.Fatal(err)
				}
				before := tree(t, dst)
				r := Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr, NewID: newID, Login: tc.login, LoginType: tc.kind}
				p, err := New(r)
				var refused *LimitedRetentionError
				if tc.want == RetentionLimited {
					if !errors.As(err, &refused) || refused.Sign != filepath.Join(dst, tc.sign) {
						t.Fatalf("not refused for %s: %v", tc.sign, err)
					}
				} else if err != nil {
					t.Fatal(err)
				} else if p.Retention != tc.want {
					t.Errorf("retention %q, want %q", p.Retention, tc.want)
				}
				if got := tree(t, dst); !slices.Equal(got, before) {
					t.Errorf("the destination was written to:\n%s\nwas\n%s", got, before)
				}
				r.AllowLimitedRetention = true
				if p, err = New(r); err != nil || p.Retention != tc.want {
					t.Errorf("allowed: %v, %+v", err, p)
				}
			})
		}
	}
}

// The migrated session can be the one that says it.
func TestRetentionSaidByTheSessionItself(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
	tr := session(t, src)
	mkfile(t, tr, ownerLine(acctB, orgB, `,"restricted":["ldr"]`, idA))
	_, err := New(Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr, Login: Owner{acctB, orgB}})
	var refused *LimitedRetentionError
	if !errors.As(err, &refused) || refused.Sign != tr {
		t.Error(err)
	}
}

// Allowing it lifts the refusal, and no restriction the session has.
func TestAllowedRetentionLeavesARestrictedOwnerAlone(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
	tr := session(t, src)
	body := ownerLine(acctA, orgA, `,"restricted":["ldr"]`, idA)
	mkfile(t, tr, body)
	mkfile(t, filepath.Join(dst, "policy-limits.json"), `{"compliance_taints":["ldr"]}`)
	p := plan(t, Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr, Login: Owner{acctB, orgB}, AllowLimitedRetention: true})
	if p.Owner != OwnerRestricted {
		t.Errorf("owner %q", p.Owner)
	}
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Verify(); err != nil {
		t.Error(err)
	}
	if got, _ := os.ReadFile(p.Transcript()); string(got) != body {
		t.Errorf("transcript %s", got)
	}
}
