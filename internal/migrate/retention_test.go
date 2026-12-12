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
// the organisation org's policy, whose hash it has. The hash is worked out by the code under test:
// TestPolicyHash compares that with what Claude Code's own functions give.
func policyStamp(org, policy string) string {
	sum := sha256.Sum256([]byte("org:" + strings.ToLower(org)))
	hash, _ := policyHash([]byte(policy))
	return `{"v":1,"identity":"` + hex.EncodeToString(sum[:]) + `","kind":"org","sha":"` + hash + `","confirmed_at":1}`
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
		{"the organisation's policy names it", ldr, policyStamp(orgB, ldr), "", "claude_enterprise", b, RetentionLimited, "policy-limits.json"},
		{"among other things", `{"restrictions":{"allow_x":{"allowed":false}},"compliance_taints":["hipaa"," LDR"]}`, policyStamp(strings.ToUpper(orgB), `{"restrictions":{"allow_x":{"allowed":false}},"compliance_taints":["hipaa"," LDR"]}`), "", "claude_team", b, RetentionLimited, "policy-limits.json"},
		{"a policy with no stamp is the login's", ldr, "", "", "", b, RetentionLimited, "policy-limits.json"},
		{"the policy names none", none, policyStamp(orgB, none), "", "claude_enterprise", b, RetentionOrdinary, ""},
		{"a policy from before there were any", `{"restrictions":{}}`, policyStamp(orgB, `{"restrictions":{}}`), "", "claude_enterprise", b, RetentionOrdinary, ""},
		{"the policy outweighs an old session", none, policyStamp(orgB, none), ownerLine(acctB, orgB, restricted, idB), "claude_enterprise", b, RetentionOrdinary, ""},
		{"another organisation's policy", ldr, policyStamp(orgA, ldr), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"another organisation's policy, at a personal login", ldr, policyStamp(orgA, ldr), "", "claude_max", b, RetentionOrdinary, ""},
		{"a stamp that cannot be read", ldr, "{", "", "claude_enterprise", b, RetentionLimited, "policy-limits.json"},
		{"a policy null", `null`, policyStamp(orgB, `null`), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"a policy null, at a personal login", `null`, policyStamp(orgB, `null`), "", "claude_max", b, RetentionUnknown, ""},
		{"a policy an empty object", `{}`, policyStamp(orgB, `{}`), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"a policy an error", `{"error":"x"}`, policyStamp(orgB, `{"error":"x"}`), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"a policy not whole", `{`, policyStamp(orgB, `{`), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"a policy not whole, at a personal login", `{`, policyStamp(orgB, `{`), "", "claude_max", b, RetentionUnknown, ""},
		{"a policy with more after it", `{"restrictions":{}} x`, policyStamp(orgB, `{"restrictions":{}} x`), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"a policy with no restrictions", `{"compliance_taints":[]}`, policyStamp(orgB, `{"compliance_taints":[]}`), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"a policy with restrictions that are not any", `{"restrictions":null,"compliance_taints":[]}`, policyStamp(orgB, `{"restrictions":null,"compliance_taints":[]}`), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"a policy with a restriction that is none", `{"restrictions":{"a":{}},"compliance_taints":[]}`, policyStamp(orgB, `{"restrictions":{"a":{}},"compliance_taints":[]}`), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"a policy whose reasons are null", `{"restrictions":{},"compliance_taints":null}`, policyStamp(orgB, `{"restrictions":{},"compliance_taints":null}`), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"a policy whose reason is a number", `{"restrictions":{},"compliance_taints":[7]}`, policyStamp(orgB, `{"restrictions":{},"compliance_taints":[7]}`), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"a policy whose reason is a number, at a personal login", `{"restrictions":{},"compliance_taints":[7]}`, policyStamp(orgB, `{"restrictions":{},"compliance_taints":[7]}`), "", "claude_max", b, RetentionUnknown, ""},
		{"a policy whose reason is an object", `{"restrictions":{},"compliance_taints":[{"name":"ldr"}]}`, policyStamp(orgB, `{"restrictions":{},"compliance_taints":[{"name":"ldr"}]}`), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"a policy with a reason among others that is no name", `{"restrictions":{},"compliance_taints":["hipaa",{"name":"ldr"}]}`, policyStamp(orgB, `{"restrictions":{},"compliance_taints":["hipaa",{"name":"ldr"}]}`), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"limited under a broken stamp, at a personal login", ldr, "{", "", "claude_max", b, RetentionLimited, "policy-limits.json"},
		{"ordinary under a broken stamp, at a personal login", none, "{", "", "claude_pro", b, RetentionUnknown, ""},
		{"under a stamp of a later kind", none, strings.Replace(policyStamp(orgB, none), `"v":1`, `"v":2`, 1), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"an API key's policy, at a personal login", ldr, strings.Replace(policyStamp(orgA, ldr), `"kind":"org"`, `"kind":"key"`, 1), "", "claude_max", b, RetentionLimited, "policy-limits.json"},
		{"an API key's policy, limited", ldr, strings.Replace(policyStamp(orgA, ldr), `"kind":"org"`, `"kind":"key"`, 1), "", "claude_enterprise", b, RetentionLimited, "policy-limits.json"},
		{"an API key's policy, not limited", none, strings.Replace(policyStamp(orgA, none), `"kind":"org"`, `"kind":"key"`, 1), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"a token's policy, limited", ldr, strings.Replace(policyStamp(orgA, ldr), `"kind":"org"`, `"kind":"token"`, 1), "", "claude_enterprise", b, RetentionLimited, "policy-limits.json"},
		{"a token's policy, not limited", none, strings.Replace(policyStamp(orgA, none), `"kind":"org"`, `"kind":"token"`, 1), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"a workload's policy, limited", ldr, strings.Replace(policyStamp(orgA, ldr), `"kind":"org"`, `"kind":"wif"`, 1), "", "claude_enterprise", b, RetentionLimited, "policy-limits.json"},
		{"a workload's policy, not limited", none, strings.Replace(policyStamp(orgA, none), `"kind":"org"`, `"kind":"wif"`, 1), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"limited, under another's stamp that it does not fit", ldr, policyStamp(orgA, none), "", "claude_enterprise", b, RetentionLimited, "policy-limits.json"},
		{"not limited, at a login that names no organisation", none, policyStamp(orgB, none), "", "", Owner{acctB, ""}, RetentionUnknown, ""},
		{"not limited, at no login", none, "", "", "", Owner{}, RetentionUnknown, ""},
		// The stamp is written first: a policy it does not fit is the one
		// from before.
		{"limited under a stamp it does not fit", ldr, policyStamp(orgB, none), "", "claude_enterprise", b, RetentionLimited, "policy-limits.json"},
		{"ordinary under a stamp it does not fit", none, policyStamp(orgB, ldr), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"another's stamp that it does not fit, at a personal login", none, policyStamp(orgA, ldr), "", "claude_max", b, RetentionUnknown, ""},
		{"ordinary, with a number that may be written otherwise", `{"restrictions":{},"n":1.50}`, strings.Replace(policyStamp(orgB, none), `"sha":"sha256:32f46cc1d6decdd0ba09111d48fec801c6786a3b712dce805f8de7affeb01ca0"`, `"sha":"sha256:3e6d3a20679f0d5717721578b0d4432dceeccfa0fca863f5270c5211ea5eaaeb"`, 1), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"a policy that cannot be used, and a restricted session", "null", "", ownerLine(acctB, orgB, restricted, idB), "claude_max", b, RetentionLimited, "projects/-other/" + idB + ".jsonl"},
		{"reasons that cannot be read", `{"compliance_taints":"ldr"}`, policyStamp(orgB, `{"compliance_taints":"ldr"}`), "", "claude_enterprise", b, RetentionUnknown, ""},
		{"a session of the organisation is restricted", "", "", transcript + ownerLine(acctA, strings.ToUpper(orgB), restricted, idB) + transcript, "claude_enterprise", b, RetentionLimited, "projects/-other/" + idB + ".jsonl"},
		{"a session of another organisation is", "", "", ownerLine(acctA, orgA, restricted, idB), "claude_enterprise", b, RetentionUnknown, ""},
		{"a session of the organisation is not", "", "", ownerLine(acctB, orgB, "", idB), "claude_enterprise", b, RetentionUnknown, ""},
		{"nothing there", "", "", "", "claude_team", b, RetentionUnknown, ""},
		{"a login of no known type", "", "", "", "", b, RetentionUnknown, ""},
		{"a Pro login", "", "", "", "claude_pro", b, RetentionOrdinary, ""},
		{"a Max login", "", "", "", "claude_max", b, RetentionOrdinary, ""},
		{"a login that names no organisation", ldr, policyStamp(orgB, ldr), "", "", Owner{acctB, ""}, RetentionLimited, "policy-limits.json"},
		{"no login", ldr, "", "", "", Owner{}, RetentionLimited, "policy-limits.json"},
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
				// The files that are there and say nothing are told of.
				if unused := tc.want == RetentionUnknown && tc.policy != ""; err == nil && p.PolicyUnused != unused {
					t.Errorf("policy unused: %v, want %v", p.PolicyUnused, unused)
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

// What cannot be read at all is not the same as no policy.
func TestRetentionOfAPolicyThatCannotBeOpened(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst")
	tr := session(t, src)
	if err := os.MkdirAll(filepath.Join(dst, "policy-limits.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := plan(t, Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr, Login: Owner{acctB, orgB}, LoginType: "claude_max"})
	if p.Retention != RetentionUnknown || !p.PolicyUnused {
		t.Errorf("retention %q, unused %v", p.Retention, p.PolicyUnused)
	}
}

// A profile's path may hold what is special in a pattern.
func TestRetentionInADirectoryWithPatternCharacters(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "[dst]*")
	tr := session(t, src)
	there := filepath.Join(dst, "projects", "-other", idB+".jsonl")
	mkfile(t, there, ownerLine(acctB, orgB, `,"restricted":["ldr"]`, idB))
	_, err := New(Request{SrcDir: src, DstDir: dst, SessionID: idA, Transcript: tr, Login: Owner{acctB, orgB}})
	var refused *LimitedRetentionError
	if !errors.As(err, &refused) || refused.Sign != there {
		t.Error(err)
	}
}

// The hashes are what Claude Code 2.1.337's own functions (q2, wG) gave for
// these under node. Where Go may write something otherwise than JavaScript
// there is none, rather than one that may be wrong.
func TestPolicyHash(t *testing.T) {
	for _, tc := range []struct{ policy, want string }{
		{`{"restrictions":{},"compliance_taints":[]}`, "sha256:32f46cc1d6decdd0ba09111d48fec801c6786a3b712dce805f8de7affeb01ca0"},
		{`{
  "restrictions": {"b": {"allowed": false, "a_b": [1, -20, null, true]}, "B": {"allowed": true}, "a": {"allowed": true}},
  "compliance_taints": ["hipaa"], "x": 9007199254740991
}`, "sha256:c60324cc273a5a9aeaccf291aa96a9744be8e1a1bf994210233819c4835a2176"},
		{`{"restrictions":{},"monitoring_notice":{"text":"a\"\\\/\b\f\n\r\t\u0001\u001f\u007f<b>&\u2028\u00e9\ud83d\ude00 é"}}`, "sha256:f0f0d108cd5bd2cbd3ce8b79fadbffc9653e403e5515ca233bf1ed7f51a41e5f"},
		{`{"restrictions":{},"n":1.50}`, ""},
		{`{"restrictions":{},"n":1e3}`, ""},
		{`{"restrictions":{},"n":-0}`, ""},
		{`{"restrictions":{},"n":9007199254740993}`, ""},
		{`{"restrictions":{},"10":1,"9":2}`, ""},
		{`{"restrictions":{},"__proto__":1}`, ""},
		{`{"restrictions":{},"é":1}`, ""},
		{`{"restrictions":{},"s":"\ud800"}`, ""},
		{"{\"restrictions\":{},\"s\":\"\xff\"}", ""},
		{`{"restrictions":{}} {}`, ""},
		{`{`, ""},
	} {
		if got, ok := policyHash([]byte(tc.policy)); got != tc.want || ok != (tc.want != "") {
			t.Errorf("%s: %q, %v, want %q", tc.policy, got, ok, tc.want)
		}
	}
}
