package migrate

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"strings"
)

// Claude Code writes the account a session belongs to into its transcript,
// as session-owner records, and asks before it goes on with a session of
// another account than the one logged in ("This session belongs to another
// account"). Of several records for a session ID the last one counts, and
// Claude Code itself appends one when a session is given to another
// account: so does a migration, in the destination's copy.

// Owner is an account and its organisation, by their UUIDs, as Claude Code
// records them. The zero Owner is an account that is not known.
type Owner struct {
	Account      string
	Organization string // "" when none is recorded
}

// OwnerState says what a migration does about the session's owner.
type OwnerState string

const (
	// OwnerChanged: the session belongs to another account or
	// organisation than the destination's, and its copy is given to the
	// destination's.
	OwnerChanged OwnerState = "changed"
	// OwnerSame: the session is the destination's account's already.
	OwnerSame OwnerState = "same"
	// OwnerNone: the transcript names no owner, and Claude Code asks
	// nothing.
	OwnerNone OwnerState = "none"
	// OwnerUnknown: the destination names no account to give the session
	// to. Nothing is changed.
	OwnerUnknown OwnerState = "unknown"
	// OwnerRestricted: the session belongs to an organisation that keeps
	// conversations for a limited time. That is not this tool's to lift:
	// nothing is changed.
	OwnerRestricted OwnerState = "restricted"
)

// recorded is what a transcript says about its owner.
type recorded struct {
	owner      Owner // the one that counts; zero when there is none
	restricted bool  // some record is marked restricted
	cut        bool  // the last line has no end
}

// readOwner reads the owner of session id from its transcript the way
// Claude Code does: the last record for the ID, except that a restricted
// one, wherever it stands and whatever ID it names, holds against a later
// one for another organisation.
func readOwner(transcript, id string) (recorded, error) {
	var out recorded
	var held Owner // the first restricted owner
	cut, err := eachOwner(transcript, func(o Owner, session string, restricted bool) bool {
		if restricted && !out.restricted {
			out.restricted, held = true, o
		}
		if session == id && o.Account != "" {
			out.owner = o
		}
		return true
	})
	if err != nil {
		return recorded{}, err
	}
	out.cut = cut
	if out.restricted && (out.owner == Owner{} || !strings.EqualFold(out.owner.Organization, held.Organization)) {
		out.owner = held
	}
	return out, nil
}

// eachOwner calls f with each session-owner record of a transcript until f
// returns false. cut: the last line read has no end.
func eachOwner(transcript string, f func(o Owner, session string, restricted bool) bool) (cut bool, err error) {
	file, err := os.Open(transcript)
	if err != nil {
		return false, err
	}
	defer file.Close()
	br := bufio.NewReaderSize(file, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return false, err
		}
		if len(line) > 0 {
			cut = line[len(line)-1] != '\n'
		}
		if o, session, restricted, ok := ownerRecord(line); ok && !f(o, session, restricted) || err == io.EOF {
			return cut, nil
		}
	}
}

// ownerRecord reads a line of a transcript as a session-owner record; ok is
// false for any other, and for one that names no account. Only a restricted
// one is returned without an account: a restriction that cannot be read
// whole is still one, and what it cannot say leaves the owner alone.
func ownerRecord(line []byte) (o Owner, session string, restricted, ok bool) {
	plain := bytes.Contains(line, []byte(`"session-owner"`))
	if !plain && !escapesOwner(line) {
		return Owner{}, "", false, false
	}
	// Claude Code skips the NULs a crash can leave before a line, and a
	// byte order mark.
	line = bytes.TrimLeft(line, "\x00\ufeff \t\r")
	var r map[string]json.RawMessage
	if json.Unmarshal(line, &r) != nil {
		if plain && bytes.Contains(line, []byte(`"restricted"`)) {
			return Owner{}, "", true, true
		}
		return Owner{}, "", false, false
	}
	text := func(key string) string {
		var s string
		json.Unmarshal(r[key], &s)
		return s
	}
	if text("type") != "session-owner" {
		return Owner{}, "", false, false
	}
	// A list of reasons. Anything else there that is not plainly nothing
	// counts as a restriction too: it is for Claude Code to say it is none.
	switch string(bytes.TrimSpace(r["restricted"])) {
	case "", "null", "false", "[]", `""`:
	default:
		restricted = true
	}
	o = Owner{text("accountUuid"), text("organizationUuid")}
	return o, text("sessionId"), restricted, restricted || o.Account != ""
}

// escapesOwner reports whether a line has an escape that "session-owner" can
// be written with: one of its letters or its dash. Most escapes are others
// (terminal colours, what Go writes for < and >), in long lines that would
// be slow to parse. The letters are all it can hide in: a name with none of
// them escaped stands in the line as it is.
func escapesOwner(line []byte) bool {
	for {
		i := bytes.Index(line, []byte(`\u00`))
		if i < 0 || len(line) < i+6 {
			return false
		}
		switch string(line[i+4 : i+6]) {
		case "73", "65", "69", "6f", "6F", "6e", "6E", "2d", "2D", "77", "72":
			return true
		}
		line = line[i+4:]
	}
}

// planOwner works out what is done about the owner, and the record to add
// when it is changed.
func (p *Plan) planOwner() error {
	has, err := readOwner(p.Request.Transcript, p.SessionID)
	if err != nil {
		return err
	}
	switch {
	// First, and for an owner that is not known in full too.
	case has.restricted && (has.owner.Account == "" || has.owner != p.Login):
		p.Owner = OwnerRestricted
	case has.owner == Owner{}:
		p.Owner = OwnerNone
	case p.Login.Account == "":
		p.Owner = OwnerUnknown
	case has.owner == p.Login:
		p.Owner = OwnerSame
	default:
		// A link is recreated as a link: there is no copy to add a record to.
		if fi, err := os.Lstat(p.Request.Transcript); err != nil {
			return err
		} else if fi.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symlink, and is copied as one: the session cannot be given to the destination's account; put the file it points to in its place first", p.Request.Transcript)
		}
		p.Owner = OwnerChanged
		// Without "via", which says how the account was signed in to and
		// is not known here: Claude Code fills it in itself.
		p.owner, err = json.Marshal(struct {
			Type         string `json:"type"`
			Account      string `json:"accountUuid"`
			Organization string `json:"organizationUuid,omitempty"`
			Session      string `json:"sessionId"`
		}{"session-owner", p.Login.Account, p.Login.Organization, p.TargetID()})
		if err != nil {
			return err
		}
		p.owner = append(p.owner, '\n')
		if has.cut {
			p.owner = append([]byte{'\n'}, p.owner...)
		}
	}
	return nil
}

// checkOwner reads the owner record at the end of the destination's
// transcript back as JSON: it must name the destination's login and the
// session, and hold nothing else. The comparison with the source adds the
// same bytes the copy did, and would share a mistake in them.
func (p *Plan) checkOwner() error {
	line, err := lastLine(p.Transcript())
	if err != nil {
		return err
	}
	want := map[string]any{"type": "session-owner", "accountUuid": p.Login.Account, "sessionId": p.TargetID()}
	if p.Login.Organization != "" {
		want["organizationUuid"] = p.Login.Organization
	}
	var got map[string]any
	if json.Unmarshal(line, &got) != nil || !maps.EqualFunc(got, want, func(a, b any) bool {
		s, ok := a.(string)
		return ok && s == b
	}) {
		return errors.New("its last record does not name the destination's account as its owner")
	}
	return nil
}

// lastLine is the last line of the file at path, which must be ended.
func lastLine(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	// Far more than an owner record takes.
	from := max(0, fi.Size()-64<<10)
	data, err := io.ReadAll(io.NewSectionReader(f, from, fi.Size()-from))
	if err != nil {
		return nil, err
	}
	data, ended := bytes.CutSuffix(data, []byte{'\n'})
	if !ended {
		return nil, fmt.Errorf("%s: its last line has no end", path)
	}
	return data[bytes.LastIndexByte(data, '\n')+1:], nil
}
