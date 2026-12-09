package tui

import "github.com/mithro/go-claude-profile/internal/sessions"

// MsgLimitsForm opens the limits form of Session (in Profile): Values are
// the limits in force on its own scope and Slice its profile's slice's, by
// property (slice.Props), as slice.ParseLimit writes them. It is the answer
// to an ActLimits with no Limits, which asks for it; the action is still
// running (one at a time) until the form is left or what it set is done.
type MsgLimitsForm struct {
	Session       sessions.Session
	Profile       string
	Values, Slice map[string]string
}
