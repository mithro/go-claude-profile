// Package tui is the full-screen profile picker: profiles on the left,
// Claude Desktop's in a section of their own and the rest grouped by
// account, each account's own profile first, and on the right the highlighted profile's actions
// and sessions. Model holds the state and is all logic (Update for a key or
// for data that arrived, View for the lines to draw); Run connects one to a
// terminal.
//
// Nothing here reads a file or runs a program. The caller sends what it
// loads as messages, in whatever order it becomes known, and the screen is
// laid out so that data arriving never moves what is already drawn: every
// cell has a fixed width and shows a dim "·" until its value is known.
package tui

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mithro/go-claude-profile/internal/inventory"
	"github.com/mithro/go-claude-profile/internal/sessions"
	"github.com/mithro/go-claude-profile/internal/term"
)

// RowKind is what a row of the left pane is.
type RowKind int

const (
	RowHeading RowKind = iota // an account, or Claude Desktop's section; not selectable
	RowProfile
	RowNew // "+ new profile" for the account
	// RowInfo is a line that says something of the row above it (the
	// account Claude Desktop's profile is logged in to); not selectable.
	RowInfo
	// RowMake is an account's own profile (Profile, named as the
	// account) that has no profile yet ("+ create"): Enter creates it, logs it in to the
	// account and starts a session in it.
	RowMake
)

// Row is one row of the left pane.
type Row struct {
	Kind    RowKind
	Text    string // RowHeading: the heading; RowInfo: what it says
	Account string // the account the row is under; "" for "not logged in"
	Profile string // RowProfile
	Xterm   int    // the account's xterm-256 colour; 0 for none
	Warn    string // RowProfile: what is wrong with it, if anything
	// Reserved: the profile is Claude Desktop's. Its row can be looked at
	// (its sessions, its plugins) and going to a running session's window
	// works; nothing is started, resumed or changed in it.
	Reserved bool
	// Own: the profile is its account's own, named as the account
	// (RowProfile; a RowMake is one too).
	Own bool
}

// selectable reports whether the cursor can be on the row.
func (r Row) selectable() bool {
	return r.Kind == RowProfile || r.Kind == RowNew || r.Kind == RowMake
}

// ReservedNote is what a key that would start or change something says on
// a reserved profile.
const ReservedNote = "is reserved for Claude Desktop: nothing is started or changed in it."

// Key identifies the row across runs, as menu.Item.Key does.
func (r Row) Key() string {
	switch r.Kind {
	case RowProfile:
		return "profile:" + r.Profile
	case RowNew:
		return "new:" + r.Account
	case RowMake:
		return "make:" + r.Profile
	}
	return ""
}

// Profile is what the right pane says about a profile before anything is
// loaded.
type Profile struct {
	Name, Dir, Account string
	Xterm              int
	Chromes            []string // default first
	Config             string   // the config recorded for it; "" for none
}

// Chrome is one Chrome of config.json.
type Chrome struct {
	Name, Kind, Account string
	Xterm               int
}

// Config is one thing a new profile can start with, and what it is in a
// few words.
type Config struct {
	Name, About string
}

// Where a session is launched.
const (
	Here      = "here"
	NewWindow = "new"
)

// The two things Enter does in a profile, remembered per profile.
const (
	DoNew    = "new"
	DoResume = "resume"
)

// ActionKind is what the user asked for.
type ActionKind int

const (
	ActNone ActionKind = iota
	ActQuit
	ActLaunch     // a new session in Profile
	ActResume     // resume Session
	ActGoto       // go to the tmux window of Session
	ActNewProfile // create profile Name for Account
	ActSettings   // open Profile's settings
	ActSetChrome  // make Chrome the default of Profile; the picker stays
	ActRefresh    // load everything again; the picker stays
	ActMigrate    // migrate's picker only: everything is chosen (Migrate.Chosen)
	// ActAsk: another question is now the one shown; the screen stays.
	// Nothing typed before that question is drawn may answer it: the loop
	// drops it (see RunScreen and RunMigrate).
	ActAsk
	// ActColumns: the monitor only. Its columns were put in another order
	// or shown or hidden (Monitor.Columns), to be kept; it stays.
	ActColumns
	// The session menu's actions on Session. Chosen from a screen they
	// keep it (Keeps) and run in the background (Background), one at a
	// time; MsgDone says when one has ended. ActResume is also the
	// picker's resume of a past session, which ends it.
	ActSuspend
	ActRestart
	ActLimits
	ActMove
)

// Action is one request from the picker.
type Action struct {
	Kind    ActionKind
	Profile string
	Session sessions.Session
	Window  string // Here or NewWindow
	// WindowChoice is what the Tab switch stands at: Window differs from
	// it for a one-off (N). It is what to start from next time.
	WindowChoice string
	Account      string
	Name         string
	// Config is what a new profile starts with; "" when the caller gave no
	// configs to choose from.
	Config string
	Chrome string
	// Remember is the row's key and what was done there, for next time.
	Remember string
	Did      string
	// Keeps: the screen goes on although Kind alone would end it (the
	// monitor, going to a session's window; an action in the background).
	Keeps bool
	// Limits are ActLimits' values, by property (MemoryHigh, CPUQuota…).
	Limits map[string]string
	// Scope is ActLimits' scope, the one the form was filled from: the
	// values are set only on it.
	Scope string
	// To is ActMove's profile.
	To string
	// Quiet: an ActRefresh that says nothing when it is done, because the
	// footer has something to say already (an action's MsgDone).
	Quiet bool
	// Signal is the signal that ended the screen while an action ran in the
	// background (a quit): the caller waits for the action, then ends as
	// the signal would have. Nil otherwise.
	Signal os.Signal
}

// Background reports whether the action is one a screen stays for while it
// runs, which it shows the end of with MsgDone: only one such runs at a time.
func (a Action) Background() bool {
	return a.Keeps && actionNames[a.Kind] != ""
}

// actionNames are the session actions that run in the background, by the
// name the screens give them.
var actionNames = map[ActionKind]string{
	ActSuspend: "suspend",
	ActResume:  "resume",
	ActRestart: "restart",
	ActLimits:  "limits",
	ActMove:    "move",
}

// ActionName is the name of a session action ("suspend"), "" for another
// kind.
func ActionName(k ActionKind) string { return actionNames[k] }

// Stays reports whether the picker goes on after the action.
func (a Action) Stays() bool {
	return a.Keeps || a.Kind == ActNone || a.Kind == ActSetChrome || a.Kind == ActRefresh || a.Kind == ActAsk || a.Kind == ActColumns
}

// Messages: data that arrived.
type (
	// MsgSnapshot is what is running and suspended, in every profile.
	MsgSnapshot struct{ Snap sessions.Snapshot }
	// MsgSessions is one profile's sessions, in display order.
	MsgSessions struct {
		Profile string
		List    []sessions.Session
	}
	// MsgDescribed is what a session's transcript says about it. Kind is
	// the kind of label (sessions.Session.LabelKind).
	MsgDescribed struct{ Profile, ID, Label, Cwd, Kind string }
	// MsgInventory is a profile's plugins, skills and MCP servers.
	MsgInventory struct {
		Profile string
		Inv     inventory.Inventory
	}
	// MsgInstalled is the installed Claude Code's version ("" if unknown).
	MsgInstalled struct{ Version string }
	// MsgChromes says which Chromes are running.
	MsgChromes struct{ Running map[string]bool }
	// MsgProfileChromes is a profile's Chromes after a change.
	MsgProfileChromes struct {
		Profile string
		Chromes []string
	}
	// MsgLoad is a message from one load of the data. Only the load
	// started last (Model.Load) is listened to: what an earlier one still
	// sends after a reload is older than what is shown.
	MsgLoad struct {
		Load int
		Msg  any
	}
	// MsgNote is a line for the bottom of the screen.
	MsgNote struct{ Text string }
	// MsgDone is sent when an action in the background has ended: Note is
	// its one line, what was done or why not, for the footer. Session is
	// the ID of the session it was on. The screen reads everything again
	// (ActRefresh), and may start another action. Command, when there is
	// one, is a command line that goes with the note, to be run elsewhere:
	// the two are then shown whole, over as many lines as they take.
	MsgDone struct{ Session, Note, Command string }
	// MsgTmux is the tmux session the picker itself runs in.
	MsgTmux struct{ Session string }
	// MsgResize is the terminal's new size.
	MsgResize struct{ W, H int }
)

type mode int

const (
	modeMain mode = iota
	modeInventory
	modeChrome
	modeHelp
	modeName   // typing a new profile's name
	modeConfig // choosing what the new profile starts with
	modeFilter // typing a filter for the sessions
)

const (
	focusLeft = iota
	focusRight
)

// The right pane's rows above the sessions.
const (
	actNew = iota
	actSettings
	actChrome
	actPlugins
	numActions
)

// Model is the picker's state.
type Model struct {
	// Set by the caller before the first View.
	Rows     []Row
	Profiles map[string]Profile
	Chromes  []Chrome
	// Configs are what a new profile can start with, the first one being
	// the usual. With none, a new profile is not asked about.
	Configs     []Config
	Home        string
	InTmux      bool
	TmuxSession string // the tmux session the picker itself is in, "" outside tmux
	Colour      bool
	Now         func() time.Time
	Window      string            // Here or NewWindow
	LastDid     map[string]string // row key → DoNew or DoResume
	Title       string            // above the panes, e.g. a note about why the picker is shown
	// Load is the number of the load of the data that is listened to: a
	// MsgLoad of another number is dropped. The caller adds one when it
	// starts loading again.
	Load int
	// CheckName says what is wrong with a name for a new profile; "" for
	// nothing. A name it refuses is not handed back as an action.
	CheckName func(name string) string
	// StartConfig is the config a new profile called name, for account
	// ("" for none), starts with when none is chosen: where the chooser
	// starts, and what the row of an account's own profile with no profile yet
	// says it will use. "" when there is none: the chooser then starts on
	// the first, and that row asks for one too. nil: the config with the
	// profile's name, else the first.
	StartConfig func(name, account string) string

	W, H int

	snap           *sessions.Snapshot
	installed      string
	installedKnown bool
	lists          map[string][]sessions.Session
	described      map[string]bool
	inv            map[string]*inventory.Inventory
	chromeRunning  map[string]bool

	lsel, loff int
	focus      int
	rsel, roff int
	mode       mode
	input      lineEditor // the name or the filter being typed
	filter     string
	scroll     int // of the inventory and help views
	// What the panes drew last has above and below it, for the borders.
	leftUp, leftDown, rightUp, rightDown int
	csel                                 int // of the Chrome chooser
	ssel                                 int // of the config chooser
	newName                              string
	note                                 string
	// told is shown in the note's place, over the last lines (View).
	told *refusal
	// joined is the rows of the last View that go on from the one before.
	joined []int

	// pendingResume: the cursor waits for the profile's sessions to load,
	// to land on the first one that can be resumed. queuedEnter: Enter was
	// pressed while it waited.
	pendingResume, queuedEnter bool

	// landed: the cursor was put on a past session by Enter on the profile or
	// r, not moved there: the next Enter resumes it as it always did, with
	// no menu, because resuming was already asked for.
	landed bool
	// menu is open over the session the cursor is on (menuSession), in the
	// right pane.
	menu        *Menu
	menuSession sessions.Session
	// Can is what the machine can do beyond claude-profile itself; the menus
	// are made with it.
	Can Abilities
	// running is the action in the background, until its MsgDone.
	running actionRunning
	// limits is the limits form, open from its MsgLimitsForm until it is
	// left; running is its action all the while.
	limits *LimitsForm
	// MoveTo are the profiles, as migrate's picker lists them, that a session
	// can be moved to (m); the caller sets them.
	MoveTo []MigrateProfile
	// move is a session's move, open from m until it is done or left.
	move *MoveBox
}

// New makes a model. last is the key of the row to start on.
func New(rows []Row, profiles map[string]Profile, last string) *Model {
	m := &Model{Rows: rows, Profiles: profiles, Now: time.Now, Window: Here, LastDid: map[string]string{},
		W: 100, H: 30, lists: map[string][]sessions.Session{}, described: map[string]bool{},
		inv: map[string]*inventory.Inventory{}}
	m.lsel = -1
	for i, r := range rows {
		// A reserved profile remembered from before it was reserved is
		// not where to start, nor is a row that would make a profile.
		if r.selectable() && r.Key() == last && !r.Reserved && r.Kind != RowMake {
			m.lsel = i
		}
	}
	if m.lsel < 0 {
		m.lsel = m.firstStart()
	}
	return m
}

// firstStart is where the cursor starts with nothing remembered: the
// first profile that can be started in, else the first row it can be on
// that does not make a profile (Claude Desktop's profile alone is still
// looked at), else the first row it can be on.
func (m *Model) firstStart() int {
	for _, ok := range []func(Row) bool{
		func(r Row) bool { return r.Kind == RowProfile && !r.Reserved },
		func(r Row) bool { return r.selectable() && r.Kind != RowMake },
	} {
		if i := slices.IndexFunc(m.Rows, ok); i >= 0 {
			return i
		}
	}
	return m.nextSelectable(-1, 1)
}

func (m *Model) nextSelectable(from, step int) int {
	for i := from + step; i >= 0 && i < len(m.Rows); i += step {
		if m.Rows[i].selectable() {
			return i
		}
	}
	return from
}

// row is the highlighted row of the left pane.
func (m *Model) row() Row {
	if m.lsel < 0 || m.lsel >= len(m.Rows) {
		return Row{Kind: RowHeading}
	}
	return m.Rows[m.lsel]
}

// Selected is the profile whose details the right pane shows; "" on a
// "+ new profile" row.
func (m *Model) Selected() string { return m.row().Profile }

// visible is the highlighted profile's sessions, through the filter. ok is
// false while they are loading.
func (m *Model) visible() (list []sessions.Session, ok bool) {
	all, ok := m.lists[m.Selected()]
	if !ok || m.filter == "" {
		return all, ok
	}
	want := strings.ToLower(m.filter)
	for _, s := range all {
		if strings.Contains(strings.ToLower(s.Label+" "+s.Cwd+" "+s.ID+" "+s.State+" "+s.Status), want) {
			list = append(list, s)
		}
	}
	return list, true
}

// cursorSession is the ID of the session the cursor is on in the right
// pane; "" when it is on an action row or the list is not shown.
func (m *Model) cursorSession() string {
	list, _ := m.visible()
	if i := m.rsel - numActions; i >= 0 && i < len(list) {
		return list[i].ID
	}
	return ""
}

// stayOn puts the cursor back on the session with that ID after the list
// changed under it: Enter must act on the session the user chose, not on
// whichever is now in its place. When the session is no longer listed the
// cursor keeps its place.
func (m *Model) stayOn(id string) {
	if id == "" {
		return
	}
	list, _ := m.visible()
	for i, s := range list {
		if s.ID == id {
			m.rsel = numActions + i
			return
		}
	}
}

// firstPast is the index in visible() of the first session Enter would
// resume; -1 for none.
func (m *Model) firstPast() int {
	list, _ := m.visible()
	for i, s := range list {
		if s.State == sessions.Past {
			return i
		}
	}
	return -1
}

// enterProfile moves to the right pane, onto what was done in this profile
// last time.
func (m *Model) enterProfile() {
	m.focus, m.rsel, m.roff = focusRight, actNew, 0
	m.pendingResume, m.queuedEnter = false, false
	if m.LastDid[m.row().Key()] != DoResume {
		return
	}
	if _, loaded := m.lists[m.Selected()]; !loaded {
		m.pendingResume = true
		return
	}
	if i := m.firstPast(); i >= 0 {
		m.rsel = numActions + i
		m.landed = true
	}
}

// cursor is the row of the right pane that is marked: where the cursor
// is, or, while it is still in the left pane, where Enter would put it.
// -1 is no row.
func (m *Model) cursor() int {
	if m.focus == focusRight {
		return m.rsel
	}
	if m.LastDid[m.row().Key()] != DoResume {
		return actNew
	}
	if _, loaded := m.lists[m.Selected()]; !loaded {
		return -1
	}
	if i := m.firstPast(); i >= 0 {
		return numActions + i
	}
	return actNew
}

func (m *Model) leaveProfile() {
	m.focus, m.pendingResume, m.queuedEnter = focusLeft, false, false
}

func (m *Model) moveLeft(step int) {
	m.lsel = m.nextSelectable(m.lsel, step)
	m.rsel, m.roff, m.filter = actNew, 0, ""
	m.pendingResume, m.queuedEnter = false, false
}

func (m *Model) moveRight(step int) {
	m.pendingResume, m.queuedEnter = false, false
	list, _ := m.visible()
	m.rsel = max(0, min(m.rsel+step, numActions+len(list)-1))
}

// jumpProfile selects the n-th profile (from 1) and enters it.
func (m *Model) jumpProfile(n int) bool {
	for i, r := range m.Rows {
		if r.Kind != RowProfile || r.Reserved {
			continue
		}
		if n--; n == 0 {
			m.lsel = i
			m.filter = ""
			m.enterProfile()
			return true
		}
	}
	return false
}

func (m *Model) launch(window string) Action {
	r := m.row()
	return Action{Kind: ActLaunch, Profile: r.Profile, Window: window, WindowChoice: m.Window, Remember: r.Key(), Did: DoNew}
}

func (m *Model) otherWindow() string {
	if m.Window == Here {
		return NewWindow
	}
	return Here
}

// activate is Enter on the right pane.
func (m *Model) activate() Action {
	r := m.row()
	switch m.rsel {
	case actNew, actSettings, actChrome:
		if m.refuseReserved(r) {
			return Action{}
		}
	}
	switch m.rsel {
	case actNew:
		return m.launch(m.Window)
	case actSettings:
		return Action{Kind: ActSettings, Profile: r.Profile}
	case actChrome:
		m.openChrome()
		return Action{}
	case actPlugins:
		m.mode, m.scroll = modeInventory, 0
		return Action{}
	}
	list, _ := m.visible()
	i := m.rsel - numActions
	if i < 0 || i >= len(list) {
		return Action{}
	}
	s := list[i]
	if s.State == sessions.Past {
		if m.refuseReserved(r) {
			return Action{}
		}
		return m.resumeAction(r, s)
	}
	// Only a past session reaches here from the queued or landed Enter, but a
	// reload can have made it a running one that is out of reach.
	if s.Tmux == nil {
		if s.State == sessions.Running {
			m.note = "That session is running (PID " + strconv.Itoa(s.PID) + ") but not in a tmux window this user can reach."
		}
		return Action{}
	}
	return Action{Kind: ActGoto, Profile: r.Profile, Session: s}
}

func (m *Model) resumeAction(r Row, s sessions.Session) Action {
	return Action{Kind: ActResume, Profile: r.Profile, Session: s, Window: m.Window, WindowChoice: m.Window, Remember: r.Key(), Did: DoResume}
}

// cursorSessionRow is the session the cursor is on in the right pane; ok
// is false on an action row or with the list not shown.
func (m *Model) cursorSessionRow() (s sessions.Session, ok bool) {
	if m.focus != focusRight {
		return s, false
	}
	list, _ := m.visible()
	i := m.rsel - numActions
	if i < 0 || i >= len(list) {
		return s, false
	}
	return list[i], true
}

// openMenu opens the menu of the session under the cursor.
func (m *Model) openMenu(s sessions.Session) {
	menu := SessionMenu(s, true, m.Can)
	m.menu, m.menuSession = &menu, s
}

// closeStaleMenu closes the menu, with a note, when its session has left the
// list or is no longer in the state the menu was made for (a past session
// resumed elsewhere is running now): what was chosen from it would act on
// something else. It reports whether it closed.
func (m *Model) closeStaleMenu() bool {
	if m.menu == nil {
		return false
	}
	for _, s := range m.lists[m.Selected()] {
		if sameSession(s, m.menuSession) {
			if s.State == m.menuSession.State && samePane(s, m.menuSession) {
				return false
			}
			m.menu, m.note = nil, "That session is now "+s.State+"; open its menu again."
			return true
		}
	}
	// Another process with its ID (started again, or the same session
	// open in another terminal) is not it: said, never acted on.
	for _, s := range m.lists[m.Selected()] {
		if s.ID == m.menuSession.ID {
			m.menu, m.note = nil, "That session is now "+s.State+"; open its menu again."
			return true
		}
	}
	m.menu, m.note = nil, "That session has ended."
	return true
}

// closeStaleLimits closes the limits form, as closeStaleMenu closes the
// menu, when its session has left its profile's list or changed state or
// pane; its action ends. It reports whether it closed.
func (m *Model) closeStaleLimits() bool {
	if m.limits == nil {
		return false
	}
	var now *sessions.Session
	for i, s := range m.lists[m.limits.Profile] {
		if sameSession(s, m.limits.Session) {
			now = &m.lists[m.limits.Profile][i]
		}
	}
	note := staleNote(now, m.limits.Session)
	if note == "" {
		return false
	}
	m.limits, m.running, m.note = nil, "", note
	return true
}

// menuSessionNow is the menu's session as the list has it now: what is
// acted on is never the copy taken when the menu opened. Only called after
// closeStaleMenu found it still there.
func (m *Model) menuSessionNow() sessions.Session {
	for _, s := range m.lists[m.Selected()] {
		if sameSession(s, m.menuSession) {
			return s
		}
	}
	return m.menuSession
}

// keyMenu is a key while the menu is open: no other key reaches the picker.
func (m *Model) keyMenu(k term.Key) Action {
	if m.closeStaleMenu() {
		return Action{}
	}
	chosen, closed := m.menu.Key(k)
	if closed {
		m.menu = nil
	}
	if chosen == nil {
		return Action{}
	}
	return m.choose(*chosen, m.menuSessionNow())
}

// choose does a menu item to s, or says why it cannot be done. Enter on
// the first item is what Enter did before the menu.
func (m *Model) choose(it MenuItem, s sessions.Session) Action {
	if it.Why != "" {
		m.note = it.Why
		return Action{}
	}
	r := m.row()
	switch it.Kind {
	case ActGoto:
		return Action{Kind: ActGoto, Profile: r.Profile, Session: s}
	case ActResume:
		if s.State != sessions.Past {
			break // a suspended session, resumed where it is
		}
		if m.refuseReserved(r) {
			return Action{}
		}
		return m.resumeAction(r, s)
	}
	if ActionName(it.Kind) == "" {
		return Action{}
	}
	if m.refuseReserved(r) {
		return Action{}
	}
	if it.Kind == ActMove {
		return m.openMove(r.Profile, s)
	}
	act, note := m.running.start(it.Kind, r.Profile, s)
	m.note = note
	return act
}

// refuseReserved says, on a reserved profile's row, that nothing is done
// there, and reports whether it did.
func (m *Model) refuseReserved(r Row) bool {
	if r.Reserved {
		m.note = r.Profile + " " + ReservedNote
	}
	return r.Reserved
}

func (m *Model) openChrome() {
	m.mode, m.csel = modeChrome, 0
	if p, ok := m.Profiles[m.Selected()]; ok && len(p.Chromes) > 0 {
		for i, c := range m.Chromes {
			if c.Name == p.Chromes[0] {
				m.csel = i
			}
		}
	}
}

// Update applies one message: a key press or data that arrived. While an
// action runs, nothing leaves the picker (q, Esc, Ctrl-C, a launch, a
// window gone to, a past session resumed): cut off, a move would be left
// half done.
func (m *Model) Update(msg any) Action {
	return m.running.holds(m.update(msg), &m.note)
}

func (m *Model) update(msg any) Action {
	switch t := msg.(type) {
	case term.Key:
		return m.key(t)
	case MsgLoad:
		if t.Load != m.Load {
			return Action{}
		}
		return m.update(t.Msg)
	case MsgResize:
		if t.W > 0 && t.H > 0 {
			m.W, m.H = t.W, t.H
		}
	case MsgSnapshot:
		m.snap = &t.Snap
	case MsgSessions:
		on := m.cursorSession()
		// The model's own copy: it writes labels into it, and the sender
		// may still be reading its list.
		m.lists[t.Profile] = slices.Clone(t.List)
		m.stayOn(on)
		for _, s := range t.List {
			if s.Transcript == "" {
				m.described[s.ID] = true // nothing more will be known
			}
		}
		defer m.closeStaleMenu()
		defer m.closeStaleLimits()
		defer m.closeStaleMove()
		if t.Profile == m.Selected() && m.pendingResume && m.focus == focusRight {
			m.pendingResume = false
			if i := m.firstPast(); i >= 0 {
				m.rsel = numActions + i
				// Landed like enterProfile does with a list already loaded: an
				// Enter after the load resumes, as one before it does.
				m.landed = !m.queuedEnter
			}
			if m.queuedEnter {
				m.queuedEnter = false
				return m.activate()
			}
		}
	case MsgDescribed:
		// A label that arrives can bring a session into a kept filter,
		// above the one the cursor is on.
		defer m.stayOn(m.cursorSession())
		list := m.lists[t.Profile]
		for i := range list {
			if list[i].ID != t.ID {
				continue
			}
			if list[i].Label == "" {
				list[i].Label, list[i].LabelKind = t.Label, t.Kind
			}
			if list[i].Cwd == "" {
				list[i].Cwd = t.Cwd
			}
		}
		m.described[t.ID] = true
	case MsgInventory:
		m.inv[t.Profile] = &t.Inv
	case MsgInstalled:
		m.installed, m.installedKnown = t.Version, true
	case MsgChromes:
		m.chromeRunning = t.Running
		if m.chromeRunning == nil {
			m.chromeRunning = map[string]bool{}
		}
	case MsgProfileChromes:
		if p, ok := m.Profiles[t.Profile]; ok {
			p.Chromes = t.Chromes
			m.Profiles[t.Profile] = p
		}
	case MsgTmux:
		m.TmuxSession = t.Session
	case MsgNote:
		m.note = t.Text
	case MsgDone:
		m.running, m.note, m.told = "", t.Note, nil
		if t.Command != "" {
			// As for the form: nothing is left over it, or under it.
			m.menu, m.note, m.told = nil, "", &refusal{t.Note, t.Command}
		}
		return Action{Kind: ActRefresh, Quiet: true}
	case MsgLimitsForm:
		switch {
		case m.mode == modeName, m.mode == modeFilter, m.menu != nil && !sameSession(m.menuSession, t.Session), m.move != nil:
			m.running, m.note = "", movedOn(t)
		default:
			m.menu, m.limits, m.note = nil, NewLimitsForm(t), ""
			m.closeStaleLimits()
		}
	}
	return Action{}
}

func (m *Model) key(k term.Key) Action {
	if k.Type == term.KeyCtrlC {
		return Action{Kind: ActQuit}
	}
	// What is pasted is text for a text input (the limits form's value, a
	// new profile's name, the filter), and no key anywhere else: a pasted z
	// or q does nothing.
	if k.Paste && m.limits == nil && (m.move != nil || m.menu != nil || m.mode != modeName && m.mode != modeFilter) {
		return Action{}
	}
	if k.Type == term.KeyUnknown || k.Type == term.KeyFocusIn || k.Type == term.KeyFocusOut {
		return Action{}
	}
	if m.W < minW || m.H < minH {
		// Nothing is shown to act on: only leaving works.
		if k.Type == term.KeyEsc || (k.Type == term.KeyRune && k.Rune == 'q') {
			return Action{Kind: ActQuit}
		}
		return Action{}
	}
	closes := m.told != nil && !m.footInUse() && closesRefusal(k)
	m.note, m.told = "", nil
	if closes {
		return Action{}
	}
	if m.limits != nil {
		if m.closeStaleLimits() {
			return Action{}
		}
		return limitsKey(&m.limits, &m.running, &m.note, k)
	}
	if m.move != nil {
		return moveKey(&m.move, &m.running, &m.note, m.sessionIn(m.move.From, m.move.Session), k)
	}
	if m.menu != nil {
		return m.keyMenu(k)
	}
	switch m.mode {
	case modeName:
		return m.keyName(k)
	case modeFilter:
		return m.keyFilter(k)
	case modeInventory, modeHelp:
		return m.keyInventory(k)
	case modeChrome:
		return m.keyChrome(k)
	case modeConfig:
		return m.keyConfig(k)
	}
	return m.keyMain(k)
}

func (m *Model) keyMain(k term.Key) Action {
	landed := m.landed
	m.landed = false
	r := m.row()
	onProfile := r.Kind == RowProfile
	page := max(1, m.sessionRows()-1)
	switch k.Type {
	case term.KeyUp:
		if m.focus == focusLeft {
			m.moveLeft(-1)
		} else {
			m.moveRight(-1)
		}
	case term.KeyDown:
		if m.focus == focusLeft {
			m.moveLeft(1)
		} else {
			m.moveRight(1)
		}
	case term.KeyPgUp:
		if m.focus == focusRight {
			m.moveRight(-page)
		}
	case term.KeyPgDn:
		if m.focus == focusRight {
			m.moveRight(page)
		}
	case term.KeyHome:
		if m.focus == focusRight {
			m.moveRight(-1 << 30)
		} else {
			m.lsel = -1
			m.moveLeft(1)
		}
	case term.KeyEnd:
		if m.focus == focusRight {
			m.moveRight(1 << 30)
		} else {
			m.lsel = len(m.Rows)
			m.moveLeft(-1)
		}
	case term.KeyRight:
		switch {
		case m.focus == focusLeft && onProfile:
			m.enterProfile()
		}
		// On "+ create", as on "+ new profile", only Enter acts.
	case term.KeyLeft:
		m.leaveProfile()
	case term.KeyEsc:
		switch {
		case m.filter != "":
			m.filter, m.rsel, m.roff = "", actNew, 0
		case m.focus == focusRight:
			m.leaveProfile()
		default:
			return Action{Kind: ActQuit}
		}
	case term.KeyTab, term.KeyBackTab:
		if !m.InTmux {
			m.note = "Not inside tmux: sessions start in this terminal."
		} else {
			m.Window = m.otherWindow()
		}
	case term.KeyCtrlR:
		m.note = "Reloading…"
		return Action{Kind: ActRefresh}
	case term.KeyEnter:
		switch {
		case r.Kind == RowNew:
			m.mode = modeName
			m.input.set("")
		case r.Kind == RowMake:
			return m.makeOwn(r)
		case m.focus == focusLeft && onProfile:
			m.enterProfile()
		case m.focus == focusRight && m.pendingResume:
			m.queuedEnter = true
		case m.focus == focusRight:
			if s, ok := m.cursorSessionRow(); ok && !landed {
				m.openMenu(s)
				return Action{}
			}
			return m.activate()
		}
	case term.KeyRune:
		// On a session the menu's letters are its menu's; elsewhere they
		// are the shortcuts they were.
		if s, ok := m.cursorSessionRow(); ok && strings.ContainsRune(menuKeys, k.Rune) {
			if it := SessionMenu(s, true, m.Can).Item(k.Rune); it != nil {
				return m.choose(*it, s)
			}
		}
		return m.shortcut(k.Rune, r, onProfile)
	}
	return Action{}
}

// makeOwn is Enter on an account's own profile with no profile yet: create it,
// named as the account, for the account, with the config it starts with
// when none is chosen, and launch in it. No name is asked, and no config
// unless there is none it starts with: as claude-NAME does at a terminal.
func (m *Model) makeOwn(r Row) Action {
	if m.CheckName != nil {
		if wrong := m.CheckName(r.Profile); wrong != "" {
			m.note = wrong
			return Action{}
		}
	}
	config := m.startConfig(r.Profile, r.Account)
	if config == "" && len(m.Configs) > 0 {
		// Nothing says which one it starts with: it is chosen here.
		m.newName, m.mode, m.ssel = r.Profile, modeConfig, 0
		return Action{}
	}
	return Action{Kind: ActNewProfile, Account: r.Account, Name: r.Profile, Config: config,
		Window: m.Window, WindowChoice: m.Window}
}

// startConfig is the config a new profile starts with when none is chosen
// (StartConfig); "" when there is none, or no configs to choose from.
func (m *Model) startConfig(name, account string) string {
	switch {
	case len(m.Configs) == 0:
		return ""
	case m.StartConfig != nil:
		return m.StartConfig(name, account)
	case slices.ContainsFunc(m.Configs, func(c Config) bool { return c.Name == name }):
		return name
	}
	return m.Configs[0].Name
}

func (m *Model) shortcut(c rune, r Row, onProfile bool) Action {
	if c >= '1' && c <= '9' {
		if !m.jumpProfile(int(c - '0')) {
			m.note = "There is no profile " + string(c) + "."
		}
		return Action{}
	}
	switch c {
	case 'q':
		return Action{Kind: ActQuit}
	case '?':
		m.mode, m.scroll = modeHelp, 0
		return Action{}
	case 'k':
		return m.keyMain(term.Key{Type: term.KeyUp})
	case 'j':
		return m.keyMain(term.Key{Type: term.KeyDown})
	case 'h':
		return m.keyMain(term.Key{Type: term.KeyLeft})
	case 'l':
		return m.keyMain(term.Key{Type: term.KeyRight})
	case '+', 'a':
		// A new profile under the account the cursor is in.
		for i := m.lsel; i < len(m.Rows); i++ {
			if m.Rows[i].Kind == RowNew && m.Rows[i].Account == r.Account {
				m.lsel, m.focus = i, focusLeft
				m.mode = modeName
				m.input.set("")
				return Action{}
			}
		}
	}
	if !onProfile {
		return Action{}
	}
	if strings.ContainsRune("nNrsc", c) && m.refuseReserved(r) {
		return Action{}
	}
	switch c {
	case 'n':
		return m.launch(m.Window)
	case 'N':
		if !m.InTmux {
			m.note = "Not inside tmux: cannot open a new window."
			return Action{}
		}
		return m.launch(NewWindow)
	case 'r':
		m.focus = focusRight
		m.pendingResume, m.queuedEnter = false, false
		if _, loaded := m.lists[m.Selected()]; !loaded {
			m.pendingResume = true
		} else if i := m.firstPast(); i >= 0 {
			m.rsel = numActions + i
			m.landed = true
		} else {
			m.note = "No past session to resume in " + r.Profile + "."
		}
	case 's':
		return Action{Kind: ActSettings, Profile: r.Profile}
	case 'c':
		m.focus = focusRight
		m.rsel = actChrome
		m.openChrome()
	case 'p':
		m.focus = focusRight
		m.rsel = actPlugins
		m.mode, m.scroll = modeInventory, 0
	case '/':
		m.focus = focusRight
		m.mode = modeFilter
		m.input.set(m.filter)
	}
	return Action{}
}

func (m *Model) keyName(k term.Key) Action {
	done, cancelled := m.input.key(k)
	switch {
	case cancelled:
		m.mode = modeMain
	case done:
		name := strings.TrimSpace(m.input.String())
		if name == "" {
			m.mode = modeMain
			return Action{}
		}
		if m.CheckName != nil {
			if wrong := m.CheckName(name); wrong != "" {
				m.note = wrong // and the name stays, to be corrected
				return Action{}
			}
		}
		if len(m.Configs) == 0 {
			return Action{Kind: ActNewProfile, Account: m.row().Account, Name: name, Window: m.Window, WindowChoice: m.Window}
		}
		// The name stays in the input: Esc in the chooser goes back to it.
		// The chooser starts on the config new gives the profile without
		// being told (StartConfig), else on the one with its name.
		m.newName, m.mode = name, modeConfig
		start := m.startConfig(name, m.row().Account)
		m.ssel = max(0, slices.IndexFunc(m.Configs, func(c Config) bool { return c.Name == start }))
	}
	return Action{}
}

// keyConfig is the chooser of what the new profile starts with.
func (m *Model) keyConfig(k term.Key) Action {
	last := len(m.Configs) - 1
	switch k.Type {
	case term.KeyEsc, term.KeyLeft:
		m.mode = modeName
		if m.row().Kind == RowMake {
			m.mode = modeMain // no name was asked for (makeOwn)
		}
	case term.KeyUp:
		m.ssel--
	case term.KeyDown:
		m.ssel++
	case term.KeyHome, term.KeyPgUp:
		m.ssel = 0
	case term.KeyEnd, term.KeyPgDn:
		m.ssel = last
	case term.KeyEnter:
		return Action{Kind: ActNewProfile, Account: m.row().Account, Name: m.newName, Config: m.Configs[m.ssel].Name,
			Window: m.Window, WindowChoice: m.Window}
	case term.KeyRune:
		switch k.Rune {
		case 'k':
			m.ssel--
		case 'j':
			m.ssel++
		}
	}
	m.ssel = max(0, min(last, m.ssel))
	return Action{}
}

func (m *Model) keyFilter(k term.Key) Action {
	done, cancelled := m.input.key(k)
	if text := m.input.String(); text != m.filter || done || cancelled {
		// A key that only moves the cursor in the line leaves the
		// session cursor where it is.
		m.filter = text
		m.rsel, m.roff = actNew, 0
	}
	switch {
	case cancelled:
		m.filter, m.mode = "", modeMain
	case done:
		list, loaded := m.visible()
		if m.filter != "" && loaded && len(list) == 0 {
			break // nothing to keep: the filter stays open to be changed
		}
		m.mode = modeMain
		if m.filter != "" && len(list) > 0 {
			m.rsel = numActions
		}
	}
	return Action{}
}

func (m *Model) keyInventory(k term.Key) Action {
	page := max(1, m.bodyRows()-4)
	switch k.Type {
	case term.KeyEsc, term.KeyLeft, term.KeyEnter:
		m.mode = modeMain
	case term.KeyUp:
		m.scroll--
	case term.KeyDown:
		m.scroll++
	case term.KeyPgUp:
		m.scroll -= page
	case term.KeyPgDn:
		m.scroll += page
	case term.KeyHome:
		m.scroll = 0
	case term.KeyEnd:
		m.scroll = 1 << 30
	case term.KeyRune:
		switch k.Rune {
		case 'q', 'p', 'h', '?':
			m.mode = modeMain
		case 'k':
			m.scroll--
		case 'j':
			m.scroll++
		case 's':
			if m.mode == modeInventory && !m.refuseReserved(m.row()) {
				return Action{Kind: ActSettings, Profile: m.Selected()}
			}
		}
	}
	m.scroll = max(0, m.scroll) // View clamps the other end
	return Action{}
}

func (m *Model) keyChrome(k term.Key) Action {
	switch k.Type {
	case term.KeyEsc, term.KeyLeft:
		m.mode = modeMain
	case term.KeyUp:
		m.csel = max(0, m.csel-1)
	case term.KeyDown:
		m.csel = min(len(m.Chromes)-1, m.csel+1)
	case term.KeyHome, term.KeyPgUp:
		m.csel = 0
	case term.KeyEnd, term.KeyPgDn:
		m.csel = len(m.Chromes) - 1
	case term.KeyEnter:
		if m.csel >= 0 && m.csel < len(m.Chromes) {
			return Action{Kind: ActSetChrome, Profile: m.Selected(), Chrome: m.Chromes[m.csel].Name}
		}
	case term.KeyRune:
		switch k.Rune {
		case 'q', 'c', 'h':
			m.mode = modeMain
		case 'k':
			m.csel = max(0, m.csel-1)
		case 'j':
			m.csel = min(len(m.Chromes)-1, m.csel+1)
		}
	}
	m.csel = max(0, m.csel)
	return Action{}
}

// sessionIn is was as profile's list has it now (sameSession); nil for
// none.
func (m *Model) sessionIn(profile string, was sessions.Session) *sessions.Session {
	for i, s := range m.lists[profile] {
		if sameSession(s, was) {
			return &m.lists[profile][i]
		}
	}
	return nil
}

// closeStaleMove closes the move box, as closeStaleMenu closes the menu,
// when its session has left its profile's list or changed state or pane.
func (m *Model) closeStaleMove() {
	if m.move == nil {
		return
	}
	if note := staleNote(m.sessionIn(m.move.From, m.move.Session), m.move.Session); note != "" {
		m.move, m.note = nil, note
	}
}

// openMove opens the move of s, in profile: the profiles it can go to. It
// is a question (ActAsk): nothing typed before it is drawn chooses one.
func (m *Model) openMove(profile string, s sessions.Session) Action {
	if m.running != "" {
		m.note = "busy: " + string(m.running)
		return Action{}
	}
	box, note := newMoveBox(s, profile, m.MoveTo)
	m.move, m.note = box, note
	if box == nil {
		return Action{}
	}
	return Action{Kind: ActAsk}
}
