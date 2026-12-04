package prep

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ClaudeExt is the Claude in Chrome extension's id.
const ClaudeExt = "fcoeoabgfenejglbffodgkkbkcdhcgfn"

// UserProfile is one profile of the user's own Chrome.
type UserProfile struct {
	Dir  string // directory name in the user-data-dir, e.g. "Profile 2"
	Name string // its name in Chrome
	// ChromeAccount is the Google account it is signed in to Chrome with
	// (the identity sync uses), not one only signed in on the web; "".
	ChromeAccount string
	// ClaudeExt is "yes", "disabled" or "no".
	ClaudeExt string
}

// primaryAccount is the email of the Google account a profile is signed in
// to Chrome with. account_info also lists accounts only signed in on the
// web; the primary one is the one google.services.account_id names.
func primaryAccount(prefs Obj) string {
	primary := str(get(prefs, "google", "services"), "account_id")
	if primary == "" {
		return ""
	}
	infos, _ := prefs["account_info"].([]any)
	for _, a := range infos {
		ao, _ := a.(Obj)
		if ao != nil && (str(ao, "account_id") == primary || str(ao, "gaia") == primary) {
			return str(ao, "email")
		}
	}
	return ""
}

func claudeExtState(path string, prefs Obj) string {
	if st, err := os.Stat(filepath.Join(path, "Extensions", ClaudeExt)); err != nil || !st.IsDir() {
		return "no"
	}
	ext := get(prefs, "extensions", "settings", ClaudeExt)
	if r, _ := ext["disable_reasons"].([]any); len(r) > 0 {
		return "disabled"
	}
	return "yes"
}

// UserProfiles lists the profiles of the Chrome in chromeDir (the user's
// own, ~/.config/google-chrome), by directory name.
func UserProfiles(chromeDir string) ([]UserProfile, error) {
	state, ok, err := readJSON(filepath.Join(chromeDir, "Local State"))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	cache := get(state, "profile", "info_cache")
	var out []UserProfile
	for dir, v := range cache {
		info, _ := v.(Obj)
		path := filepath.Join(chromeDir, dir)
		prefs, _, _ := readJSON(filepath.Join(path, "Preferences"))
		if prefs == nil {
			prefs = Obj{}
		}
		account := str(info, "user_name")
		if account == "" {
			account = primaryAccount(prefs)
		}
		out = append(out, UserProfile{Dir: dir, Name: str(info, "name"), ChromeAccount: account,
			ClaudeExt: claudeExtState(path, prefs)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Dir < out[j].Dir })
	return out, nil
}

// Matching lists the profiles signed in to Chrome as account; only if there
// are none, the profiles named after it that are not signed in as somebody
// else.
func Matching(account string, profiles []UserProfile) []UserProfile {
	var signedIn, named []UserProfile
	for _, p := range profiles {
		if strings.EqualFold(p.ChromeAccount, account) {
			signedIn = append(signedIn, p)
		}
		if strings.EqualFold(p.Name, account) && p.ChromeAccount == "" {
			named = append(named, p)
		}
	}
	if len(signedIn) > 0 {
		return signedIn
	}
	return named
}

// Pick is the one profile to copy for account; ok is false when there is
// none, and an error when several match.
func Pick(account string, profiles []UserProfile) (UserProfile, bool, error) {
	m := Matching(account, profiles)
	switch len(m) {
	case 0:
		return UserProfile{}, false, nil
	case 1:
		return m[0], true, nil
	}
	var dirs []string
	for _, p := range m {
		dirs = append(dirs, p.Dir)
	}
	return UserProfile{}, false, fmt.Errorf("%d Chrome profiles match %s (%s)", len(m), account, strings.Join(dirs, ", "))
}
