package migrate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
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
// for it at each start, on a Team, Enterprise or API key login. On a Pro or
// Max one it asks only where the machine's administrator decides which login
// is used, so there is normally no such file.

// Retention is what a profile's files say about limited retention in the
// organisation of its login.
type Retention string

const (
	RetentionLimited Retention = "limited"
	// RetentionOrdinary: the organisation's policy does not name it, or the
	// login is a personal one and has no policy saved.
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
	path := filepath.Join(p.DstDir, "policy-limits.json")
	policy := readPolicy(path, p.Login)
	// The policy is the newest word on it: Claude Code renews it each time
	// it starts.
	switch policy {
	case policyLimited:
		return RetentionLimited, path
	case policyOrdinary:
		return RetentionOrdinary, ""
	case policyNone, policyOther:
		if p.LoginType == "claude_pro" || p.LoginType == "claude_max" {
			return RetentionOrdinary, ""
		}
	}
	p.PolicyUnused = policy != policyNone
	if p.Login.Organization == "" {
		return RetentionUnknown, ""
	}
	// Without it, a session that this organisation restricted shows that
	// it had limited retention when that was written. None shows nothing,
	// and nor does what cannot be read.
	transcripts := []string{p.Request.Transcript}
	projects := filepath.Join(p.DstDir, "projects")
	dirs, _ := names(projects, func(string) bool { return true })
	for _, d := range dirs {
		there, _ := names(filepath.Join(projects, d), func(n string) bool { return strings.HasSuffix(n, ".jsonl") })
		for _, n := range there {
			transcripts = append(transcripts, filepath.Join(projects, d, n))
		}
	}
	for _, transcript := range transcripts {
		found := false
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

// savedPolicy is what the organisation policy saved in a profile tells.
type savedPolicy int

const (
	policyNone     savedPolicy = iota // there is none
	policyOther                       // another organisation's, as after a change of login
	policyUnusable                    // there is one, which tells nothing for certain
	policyLimited
	policyOrdinary
)

// reasonName is a well-formed entry of compliance_taints, by Claude Code's
// own pattern.
var reasonName = regexp.MustCompile(`^[a-z0-9_-]+$`)

// readPolicy reads the organisation policy that Claude Code keeps at path,
// for the account login. Only a policy that Claude Code would accept, and
// that the stamp beside it fits, is one without limited retention. One that
// names it is limited even where Claude Code would not use it, or it is an
// API key's or a token's, whose organisation the stamp does not say: it is
// a policy of something this profile was used with, and the caller can allow
// it. Only one that is certainly another organisation's is not.
//
// Whose it is stands in the stamp, as a hash. A policy with no stamp (an
// older Claude Code's) is taken for the login's, as Claude Code takes it.
// The stamp is written first, with the policy's hash: one that does not fit
// is beside the policy from before, and then says nothing of whose that is
// when it names another organisation.
func readPolicy(path string, login Owner) savedPolicy {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return policyNone
	}
	if err != nil {
		return policyUnusable
	}
	limited, whole := readReasons(data)
	stamp, stamped, err := readStamp(path + ".stamp.json")
	known := err == nil && login.Account != ""
	ours, fits := known, true
	if known && stamped {
		hash, ok := policyHash(data)
		fits = ok && hash == stamp.Hash
		whose := sha256.Sum256([]byte("org:" + strings.ToLower(login.Organization)))
		ours = login.Organization != "" && stamp.Identity == hex.EncodeToString(whose[:])
		if login.Organization != "" && !ours && stamp.Kind == "org" && fits {
			return policyOther
		}
	}
	switch {
	case limited:
		return policyLimited
	case ours && whole && fits:
		return policyOrdinary
	}
	return policyUnusable
}

// readReasons reads whether a policy names limited retention among its
// reasons, and whether it is whole: what Claude Code's schema asks of it,
// and no reason there that cannot be read.
func readReasons(data []byte) (limited, whole bool) {
	var policy map[string]json.RawMessage
	if json.Unmarshal(data, &policy) != nil {
		return false, false
	}
	var restrictions map[string]map[string]any
	whole = json.Unmarshal(policy["restrictions"], &restrictions) == nil && restrictions != nil
	for _, r := range restrictions {
		_, ok := r["allowed"].(bool)
		whole = whole && ok
	}
	if policy["compliance_taints"] == nil {
		return false, whole // from before there were any
	}
	var reasons []any
	if json.Unmarshal(policy["compliance_taints"], &reasons) != nil || reasons == nil {
		return false, false
	}
	for _, r := range reasons {
		s, _ := r.(string)
		s = strings.ToLower(strings.TrimSpace(s))
		limited = limited || s == limitedRetention
		whole = whole && reasonName.MatchString(s)
	}
	return limited, whole
}

// policyStampFile is what is read of the stamp beside a policy.
type policyStampFile struct {
	Version  int    `json:"v"`
	Identity string `json:"identity"`
	Kind     string `json:"kind"` // org, key, wif or token: what Identity is of
	Hash     string `json:"sha"`
}

// readStamp reads the stamp at path. ok is false when there is none; one
// that Claude Code would not take is an error.
func readStamp(path string) (s policyStampFile, ok bool, err error) {
	// Claude Code does not follow a link to it.
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, false, nil
	}
	if err != nil {
		return s, false, err
	}
	if !fi.Mode().IsRegular() {
		return s, false, errors.New(path + " is not a regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return s, false, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s, false, err
	}
	if s.Version != 1 || len(s.Identity) != sha256.Size*2 || s.Hash == "" {
		return s, false, errors.New(path + " is not a stamp that is known here")
	}
	return s, true, nil
}

// policyHash is Claude Code's hash of a policy: of its JSON as JavaScript
// writes it, with no spaces and every object's keys in order. ok is false
// when the policy holds something that Go and JavaScript may read or write
// differently: the hash could then be wrong without the policy being so.
func policyHash(data []byte) (hash string, ok bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var policy any
	if dec.Decode(&policy) != nil {
		return "", false
	}
	if _, err := dec.Token(); err != io.EOF {
		return "", false
	}
	out, ok := appendJS(nil, policy)
	if !ok {
		return "", false
	}
	sum := sha256.Sum256(out)
	return "sha256:" + hex.EncodeToString(sum[:]), true
}

// appendJS appends v to b as JSON.stringify writes it, with sorted keys.
func appendJS(b []byte, v any) (_ []byte, ok bool) {
	switch v := v.(type) {
	case nil:
		return append(b, "null"...), true
	case bool:
		return strconv.AppendBool(b, v), true
	case json.Number:
		// A whole number that JavaScript holds exactly, and no other.
		n, err := strconv.ParseInt(v.String(), 10, 64)
		if err != nil || n < -(1<<53-1) || n > 1<<53-1 || strconv.FormatInt(n, 10) != v.String() {
			return b, false
		}
		return strconv.AppendInt(b, n, 10), true
	case string:
		return appendJSString(b, v)
	case []any:
		b = append(b, '[')
		for i, e := range v {
			if i > 0 {
				b = append(b, ',')
			}
			if b, ok = appendJS(b, e); !ok {
				return b, false
			}
		}
		return append(b, ']'), true
	case map[string]any:
		b = append(b, '{')
		for i, k := range slices.Sorted(maps.Keys(v)) {
			// JavaScript puts a key that is a number first, whatever the
			// order asked for, and sorts by UTF-16 units, which is the same
			// as by bytes for ASCII.
			if !plainKey(k) {
				return b, false
			}
			if i > 0 {
				b = append(b, ',')
			}
			if b, ok = appendJSString(b, k); !ok {
				return b, false
			}
			if b, ok = appendJS(append(b, ':'), v[k]); !ok {
				return b, false
			}
		}
		return append(b, '}'), true
	}
	return b, false
}

// plainKey reports whether an object's key is an ordinary one to
// JavaScript, and ASCII.
func plainKey(k string) bool {
	number := k != ""
	for i := range len(k) {
		if k[i] >= utf8.RuneSelf {
			return false
		}
		number = number && k[i] >= '0' && k[i] <= '9'
	}
	return !number && k != "__proto__"
}

func appendJSString(b []byte, s string) (_ []byte, ok bool) {
	// What Go puts for half a surrogate pair, which JavaScript keeps, and
	// for bytes that are not UTF-8.
	if strings.ContainsRune(s, utf8.RuneError) {
		return b, false
	}
	b = append(b, '"')
	for i := range len(s) {
		switch c := s[i]; {
		case c == '"' || c == '\\':
			b = append(b, '\\', c)
		case c >= ' ':
			b = append(b, c)
		default:
			if j := strings.IndexByte("\b\f\n\r\t", c); j >= 0 {
				b = append(b, '\\', "bfnrt"[j])
			} else {
				b = fmt.Appendf(b, `\u%04x`, c)
			}
		}
	}
	return append(b, '"'), true
}
