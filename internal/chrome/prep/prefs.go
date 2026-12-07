package prep

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/mithro/go-claude-profile/internal/chrome/theme"
	"github.com/mithro/go-claude-profile/internal/colour"
)

func jsonNumber(s string) json.Number { return json.Number(s) }

// Purpose is what a purpose Chrome's preferences need; zero for an account
// Chrome.
type Purpose struct {
	Name string // the purpose, e.g. "discord"
}

// SeedColour, when set, writes Chrome's own seed-colour theme
// (browser.theme.user_color2): the fallback for a profile that cannot take
// the theme extension. Chrome turns it into a muted palette.
type SeedColour struct {
	Hex string // "#rrggbb"
}

// HardenPrefs writes the preferences that keep a Chrome quiet and unlinked
// into dir/Default/Preferences; dest is the user-data-dir Chrome will run on
// (dir is the same directory, or the copy that will be renamed to it).
func HardenPrefs(dir, dest string, purpose Purpose, seed *SeedColour) error {
	path := filepath.Join(dir, "Default", "Preferences")
	prefs, _, err := readJSON(path)
	if err != nil {
		return err
	}
	if prefs == nil {
		prefs = Obj{}
	}
	put(prefs, false, "signin", "allowed") // no Chrome sign-in, so no sync
	put(prefs, false, "signin", "allowed_on_next_startup")
	put(prefs, 2, "profile", "default_content_setting_values", "notifications") // host desktop popups
	put(prefs, false, "download", "prompt_for_download")
	put(prefs, filepath.Join(dest, "Downloads"), "download", "default_directory")
	put(prefs, []any{}, "pinned_tabs") // else it opens the user's mail and chats
	put(prefs, []any{}, "session", "startup_urls")
	put(prefs, 5, "session", "restore_on_startup") // start on the new tab page
	put(prefs, "Normal", "profile", "exit_type")   // a running Chrome's profile says "Crashed"
	put(prefs, true, "browser", "has_seen_welcome_page")
	if purpose.Name != "" {
		// Chrome drops session cookies, and with them some logins, unless
		// it is to continue where it left off. No tabs return: DropSession.
		put(prefs, 1, "session", "restore_on_startup")
		put(prefs, true, "credentials_enable_service")
		put(prefs, false, "autofill", "profile_enabled")
		put(prefs, false, "autofill", "credit_card_enabled")
		put(prefs, false, "search", "suggest_enabled")
		put(prefs, false, "translate", "enabled")
	}
	if seed != nil {
		v, err := colour.ChromeUserColor(seed.Hex)
		if err != nil {
			return err
		}
		put(prefs, v, "browser", "theme", "user_color2")
		put(prefs, 3, "browser", "theme", "color_variant2")
		put(prefs, 2, "browser", "theme", "color_scheme2")
		put(prefs, false, "browser", "theme", "is_grayscale2")
		put(prefs, Obj{"id": theme.SeedID, "system_theme": 0}, "extensions", "theme")
	}
	if err := os.MkdirAll(filepath.Join(dir, "Downloads"), 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return writeJSON(path, prefs)
}

// SetProfileName names the profile in dir/Default as Chrome shows it in its
// profile menu and picker: in its Preferences (profile.name) and in the
// user-data-dir's Local State (profile.info_cache.Default), marked in both
// as not Chrome's default name (profile.using_default_name,
// is_using_default_name), so that Chrome keeps it rather than reverting to
// "Person 1" or a copied profile's name. dir/Default is made if missing. A
// profile, info_cache or Default entry that is not an object is replaced,
// as Chrome ignores it; nothing else in either file changes. A file that
// cannot be read as JSON is an error and is left as it is.
func SetProfileName(dir, name string) error {
	prefsPath := filepath.Join(dir, "Default", "Preferences")
	prefs, _, err := readJSON(prefsPath)
	if err != nil {
		return err
	}
	if prefs == nil {
		prefs = Obj{}
	}
	put(prefs, name, "profile", "name")
	put(prefs, false, "profile", "using_default_name")
	statePath := filepath.Join(dir, "Local State")
	local, _, err := readJSON(statePath)
	if err != nil {
		return err
	}
	if local == nil {
		local = Obj{}
	}
	entry := obj(obj(obj(local, "profile"), "info_cache"), "Default")
	entry["name"] = name
	entry["is_using_default_name"] = false
	if err := os.MkdirAll(filepath.Dir(prefsPath), 0o700); err != nil {
		return err
	}
	if err := writeJSON(prefsPath, prefs); err != nil {
		return err
	}
	return writeJSON(statePath, local)
}
