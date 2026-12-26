package monitor

import (
	"encoding/json"

	"github.com/mithro/go-claude-profile/internal/colour"
)

// ReportProtocol is the number of the protocol a reporter speaks
// (claude-profile global-monitor --report): a hello, then a reading for
// each line that says read.
const ReportProtocol = 1

// Hello is the first line a reporter writes.
type Hello struct {
	// Protocol is ReportProtocol there; 0 means the line is no hello.
	Protocol int `json:"claude_profile_report"`
	// Version is its claude-profile's; Host, the machine's own name for
	// itself.
	Version string `json:"version"`
	Host    string `json:"host"`
}

// Reading is each later line: one reading, whether it was made with the
// transcripts, and the colours of the accounts there.
type Reading struct {
	Reading *Report                  `json:"reading"`
	Full    bool                     `json:"full"`
	Colours map[string]colour.Colour `json:"colours"`
}

// Report is a reading as it is sent to another machine: Snapshot's JSON
// (what monitor --json prints) and also the fields that JSON leaves out
// and Rows needs. monitor --json does not gain them: its keys are an
// interface of their own.
type Report struct{ Snapshot }

// What Snapshot's JSON leaves out, of a session and of a profile.
type sessionExtra struct {
	OwnScope   bool   `json:"own_scope"`
	Counted    bool   `json:"counted"`
	Sharers    int    `json:"sharers"`
	Inside     int    `json:"inside"`
	InsideComm string `json:"inside_comm"`
}

type sliceExtra struct {
	Reserved bool `json:"reserved"`
	Own      bool `json:"own"`
}

// with is one object's JSON with the keys of extra added.
func with(v, extra any) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	for _, part := range []any{v, extra} {
		data, err := json.Marshal(part)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &fields); err != nil {
			return nil, err
		}
	}
	return json.Marshal(fields)
}

// MarshalJSON is Snapshot's JSON, whatever keys it has now or gets later,
// with each session's and each profile's extra keys.
func (r Report) MarshalJSON() ([]byte, error) {
	data, err := json.Marshal(r.Snapshot)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	sessions := make([]json.RawMessage, len(r.Sessions))
	for i, s := range r.Sessions {
		if sessions[i], err = with(s, sessionExtra{s.OwnScope, s.Counted, s.Sharers, s.Inside, s.InsideComm}); err != nil {
			return nil, err
		}
	}
	profiles := make([]json.RawMessage, len(r.Profiles))
	for i, p := range r.Profiles {
		if profiles[i], err = with(p, sliceExtra{p.Reserved, p.Own}); err != nil {
			return nil, err
		}
	}
	if fields["sessions"], err = json.Marshal(sessions); err != nil {
		return nil, err
	}
	if fields["profiles"], err = json.Marshal(profiles); err != nil {
		return nil, err
	}
	return json.Marshal(fields)
}

// UnmarshalJSON reads a report, of this version or another: a key it
// does not know is passed over, and one that is not there leaves its
// field as nothing.
func (r *Report) UnmarshalJSON(data []byte) error {
	var snap Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return err
	}
	var extra struct {
		Sessions []sessionExtra `json:"sessions"`
		Profiles []sliceExtra   `json:"profiles"`
	}
	if err := json.Unmarshal(data, &extra); err != nil {
		return err
	}
	for i := range snap.Sessions {
		e := extra.Sessions[i]
		s := &snap.Sessions[i]
		s.OwnScope, s.Counted, s.Sharers, s.Inside, s.InsideComm = e.OwnScope, e.Counted, e.Sharers, e.Inside, e.InsideComm
	}
	for i := range snap.Profiles {
		snap.Profiles[i].Reserved, snap.Profiles[i].Own = extra.Profiles[i].Reserved, extra.Profiles[i].Own
	}
	// Never nil, as Take makes them: who lays the rows out need not ask.
	if snap.Profiles == nil {
		snap.Profiles = []Slice{}
	}
	if snap.Sessions == nil {
		snap.Sessions = []Session{}
	}
	if snap.Chromes == nil {
		snap.Chromes = []Chrome{}
	}
	r.Snapshot = snap
	return nil
}
