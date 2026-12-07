package resume

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mithro/go-claude-profile/internal/profile"
)

const (
	idT1 = "cccccccc-bbbb-cccc-dddd-eeeeeeeeeeee"
	idT2 = "dddddddd-bbbb-cccc-dddd-eeeeeeeeeeee"
	idT3 = "eeeeeeee-bbbb-cccc-dddd-eeeeeeeeeeee"
)

func aiTitle(name, id string) string {
	return `{"type":"ai-title","aiTitle":"` + name + `","sessionId":"` + id + `"}`
}

func TestInfoKind(t *testing.T) {
	cases := []struct {
		info Info
		want string
	}{
		{Info{Title: "set", AITitle: "Generated"}, KindSet},
		{Info{Agent: "agent", AITitle: "Generated"}, KindSet},
		{Info{AITitle: "Generated", LastPrompt: "do it"}, KindGenerated},
		{Info{LastPrompt: "do it"}, KindPrompt},
		{Info{Cwd: "/x"}, KindNone},
	}
	for _, c := range cases {
		if got := c.info.Kind(); got != c.want {
			t.Errorf("%+v: kind %q, want %q", c.info, got, c.want)
		}
	}
}

// Generated lists the sessions the list shows under a generated title: the
// ones with no name of their own in the transcript, but for those the
// caller knows to be listed under another name.
func TestGenerated(t *testing.T) {
	home := t.TempDir()
	work := filepath.Join(home, ".claude-work")
	def := filepath.Join(home, ".claude")
	ps := []profile.Profile{{Name: "default", Dir: def, Default: true}, {Name: "work", Dir: work}}
	plain := filepath.Join(work, "projects", "-x", idA+".jsonl")
	mkfile(t, plain, lines(aiTitle("Old title", idA), padding(100), aiTitle("Fix the login bug", idA)))
	// A name wins over the title: the list shows the name.
	mkfile(t, filepath.Join(work, "projects", "-x", idB+".jsonl"), lines(aiTitle("Fix the logout bug", idB), title("my-name", idB)))
	// So does a running session's name in the registry, which the caller
	// knows: a registry file alone says nothing (the process may be gone).
	skipped := filepath.Join(work, "projects", "-x", idT1+".jsonl")
	mkfile(t, skipped, lines(aiTitle("Fix the build", idT1)))
	mkfile(t, filepath.Join(work, "sessions", "4242.json"), `{"pid":4242,"sessionId":"`+idT1+`","name":"runner"}`)
	// A transcript that is no session's (the list shows only those named
	// by a session ID), and one that is not a file.
	mkfile(t, filepath.Join(work, "projects", "-x", "agent-abc123.jsonl"), lines(aiTitle("Fix the agent", idA)))
	mkfile(t, filepath.Join(work, "projects", "-x", idT3+".jsonl", "file"), lines(aiTitle("Fix the directory", idT3)))
	// Only a last prompt: nothing generated.
	mkfile(t, filepath.Join(def, "projects", "-y", idT2+".jsonl"), `{"type":"last-prompt","lastPrompt":"Fix the login bug"}`+"\n")

	got, err := Generated(ps, func(profile, id string) bool { return profile == "work" && id == idT1 })
	if err != nil {
		t.Fatal(err)
	}
	want := []Titled{{Hit: Hit{Profile: "work", SessionID: idA, Transcript: resolved(t, plain)}, Title: "Fix the login bug"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Generated:\n got %+v\nwant %+v", got, want)
	}
	// Nothing skipped: the registry file hides nothing.
	got, err = Generated(ps, nil)
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, Titled{Hit: Hit{Profile: "work", SessionID: idT1, Transcript: resolved(t, skipped)}, Title: "Fix the build"})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Generated, nothing skipped:\n got %+v\nwant %+v", got, want)
	}
}

func TestMatchTitle(t *testing.T) {
	list := []Titled{
		{Hit: Hit{Profile: "a", SessionID: "1"}, Title: "Fix the login bug"},
		{Hit: Hit{Profile: "a", SessionID: "2"}, Title: "Fix the login bug again"},
		{Hit: Hit{Profile: "b", SessionID: "3"}, Title: "Write  the\tdocs"},
		{Hit: Hit{Profile: "b", SessionID: "4"}, Title: "write the docs"},
		{Hit: Hit{Profile: "b", SessionID: "5"}, Title: "Résumé parser"},
		// As the lists show it: sessions "Tidy up the repo", the picker
		// "Tidy up\u200btherepo" (the character that turns the text round is
		// dropped there) and "Star \u2b50 chart".
		{Hit: Hit{Profile: "c", SessionID: "6"}, Title: "Tidy\x1b\x07up\u200bthe\u202erepo"},
		{Hit: Hit{Profile: "c", SessionID: "7"}, Title: "Star \u2b50\ufe0f chart"},
	}
	cases := []struct {
		value string
		want  []string // session IDs
	}{
		{"Fix the login bug", []string{"1"}},        // exact wins over the longer title
		{"fix THE login bug", []string{"1"}},        // case ignored
		{"Fix the login bug a", []string{"2"}},      // a unique prefix
		{"fix", []string{"1", "2"}},                 // a prefix of several
		{"write the docs", []string{"3", "4"}},      // exact twice; spaces are one space
		{"  write the   docs ", []string{"3", "4"}}, // in what is typed too
		{"RÉSUMÉ", []string{"5"}},
		{"login", nil}, // not a prefix
		{"", nil},
		{"   ", nil},
		{"\u200b", nil},                         // nothing that can be seen is no start of every title
		{"tidy up the repo", []string{"6"}},     // the text of sessions
		{"Tidy up\u200btherepo", []string{"6"}}, // the picker's cell, copied
		{"tidy uptherepo", []string{"6"}},       // and read off it
		{"tidy upthe", []string{"6"}},
		{"Tidy\x1b\x07up\u200bthe\u202erepo", []string{"6"}}, // as the transcript holds it (the JSON's label)
		{"\ufe0f", nil},                                      // nothing in the cell, and no title's start as text
		{"tidy up the r", []string{"6"}},
		{"Star \u2b50\ufe0f chart", []string{"7"}},
		{"star \u2b50 chart", []string{"7"}},
		{"star \u2b50 c", []string{"7"}},
	}
	for _, c := range cases {
		var got []string
		for _, m := range MatchTitle(list, c.value) {
			got = append(got, m.SessionID)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("MatchTitle(%q) = %v, want %v", c.value, got, c.want)
		}
	}
}
