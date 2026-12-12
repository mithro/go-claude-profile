package migrate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// An organisation with limited retention keeps conversations for a set time
// only. Claude Code marks a session that is resumed on such an
// organisation's login as restricted to it (session-owner's restricted,
// reason "ldr"), and from then on refuses to resume it on another
// organisation's. A session migrated there may so never come back, and it is
// refused unless the caller allows it.
//
// The organisation's server says which it is, and Claude Code (as of
// 2.1.337) keeps the answer in the profile, in policy-limits.json. It asks
// for it at each start, on a Team, Enterprise or API key login only: a Pro
// or Max one has no such policy, and no such file.

// Retention is what a profile's files say about limited retention in the
// organisation of its login.
type Retention string

const (
	RetentionLimited Retention = "limited"
	// RetentionOrdinary: the organisation's policy does not name it, or the
	// login is a personal one, which has no such policy.
	RetentionOrdinary Retention = "ordinary"
	// RetentionUnknown: nothing there says. That is no answer, and not a no.
	RetentionUnknown Retention = "unknown"
)

// limitedRetention is the reason's name in Claude Code's records.
const limitedRetention = "ldr"

// LimitedRetentionError is New's refusal to put a session in a profile whose
// organisation has limited retention.
type LimitedRetentionError struct {
	Sign string // the file that says so
}

func (e *LimitedRetentionError) Error() string {
	return "the destination's organisation has limited retention (" + e.Sign + " says so)"
}

// planRetention works out what is known of the destination's retention, and
// refuses a limited one that the request does not allow.
func (p *Plan) planRetention() error {
	var sign string
	p.Retention, sign = p.readRetention()
	if p.Retention == RetentionLimited && !p.AllowLimitedRetention {
		return &LimitedRetentionError{Sign: sign}
	}
	return nil
}

// readRetention reads what the destination says of its organisation's
// retention, and for a limited one the file that says it.
func (p *Plan) readRetention() (Retention, string) {
	if p.Login.Account == "" {
		return RetentionUnknown, ""
	}
	path := filepath.Join(p.DstDir, "policy-limits.json")
	// The policy is the newest word on it: Claude Code renews it each time
	// it starts.
	switch limited, ok := readPolicy(path, p.Login.Organization); {
	case ok && limited:
		return RetentionLimited, path
	case ok, p.LoginType == "claude_pro", p.LoginType == "claude_max":
		return RetentionOrdinary, ""
	}
	if p.Login.Organization == "" {
		return RetentionUnknown, ""
	}
	// Without it, a session that this organisation restricted shows that
	// it had limited retention when that was written. None shows nothing.
	there, _ := filepath.Glob(filepath.Join(p.DstDir, "projects", "*", "*.jsonl"))
	for _, transcript := range append(there, p.Request.Transcript) {
		found := false
		// One that cannot be read says nothing.
		eachOwner(transcript, func(o Owner, _ string, restricted bool) bool {
			found = restricted && strings.EqualFold(o.Organization, p.Login.Organization)
			return !found
		})
		if found {
			return RetentionLimited, transcript
		}
	}
	return RetentionUnknown, ""
}

// readPolicy reads whether the organisation policy that Claude Code keeps at
// path names limited retention. ok is false when there is none, it cannot be
// read, or it is another organisation's, as after a change of login.
//
// Whose it is stands in the stamp beside it, as a hash. A policy with no
// stamp (an older Claude Code's) is taken for the login's, as Claude Code
// takes it. The stamp has a hash of the policy as well, which is not
// compared: it guards against a write cut short.
func readPolicy(path, organization string) (limited, ok bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, false
	}
	var policy struct {
		Reasons []any `json:"compliance_taints"`
	}
	if json.Unmarshal(data, &policy) != nil {
		return false, false
	}
	if data, err = os.ReadFile(path + ".stamp.json"); err == nil {
		var stamp struct {
			Identity string `json:"identity"`
		}
		whose := sha256.Sum256([]byte("org:" + strings.ToLower(organization)))
		if json.Unmarshal(data, &stamp) != nil || stamp.Identity != hex.EncodeToString(whose[:]) {
			return false, false
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, false
	}
	for _, r := range policy.Reasons {
		if s, _ := r.(string); strings.EqualFold(strings.TrimSpace(s), limitedRetention) {
			return true, true
		}
	}
	return false, true
}
