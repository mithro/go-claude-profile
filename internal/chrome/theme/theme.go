// Package theme makes the theme extension that gives a Chrome its
// account's exact colour, works out the ID Chrome gives it when it is
// loaded unpacked, and tells whether a profile uses it.
//
// Chrome ignores --load-extension. The extension is installed by
// registering it, as loaded unpacked from its directory, in the profile's
// Preferences while its Chrome is stopped (prep.EnsureTheme, at every
// start); its ID follows from that directory.
package theme

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/mithro/go-claude-profile/internal/colour"
)

// RGB is a colour as Chrome's theme manifests write it.
type RGB [3]int

func parse(hex string) (RGB, error) {
	v, err := colour.ParseHex(hex)
	if err != nil {
		return RGB{}, err
	}
	return RGB{int(v >> 16), int(v >> 8 & 0xff), int(v & 0xff)}, nil
}

// mix is a blended toward b by t (0: a, 1: b).
func mix(a, b RGB, t float64) RGB {
	var out RGB
	for i := range out {
		out[i] = int(math.Round(float64(a[i])*(1-t) + float64(b[i])*t))
	}
	return out
}

func luminance(c RGB) float64 {
	var l [3]float64
	for i, v := range c {
		s := float64(v) / 255
		if s <= 0.03928 {
			l[i] = s / 12.92
		} else {
			l[i] = math.Pow((s+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*l[0] + 0.7152*l[1] + 0.0722*l[2]
}

// Contrast is the WCAG contrast ratio of two colours, from 1 to 21.
func Contrast(a, b RGB) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

var (
	black = RGB{0, 0, 0}
	white = RGB{255, 255, 255}
)

// TextOn is black or white, whichever reads better on bg.
func TextOn(bg RGB) RGB {
	if Contrast(black, bg) >= Contrast(white, bg) {
		return black
	}
	return white
}

// Manifest is a theme extension's manifest.json.
type Manifest struct {
	ManifestVersion int    `json:"manifest_version"`
	Name            string `json:"name"`
	Version         string `json:"version"`
	Description     string `json:"description"`
	Theme           struct {
		Colors map[string]RGB `json:"colors"`
	} `json:"theme"`
}

// NewManifest is the theme for colour c, named name: the window frame in the
// light colour (the stronger one, which reads on white), the inactive frame
// in the dark one, a pale toolbar and new tab page of the same hue, and text
// in black or white, whichever has the better contrast.
func NewManifest(name string, c colour.Colour) (Manifest, error) {
	light, err := parse(c.Light)
	if err != nil {
		return Manifest{}, fmt.Errorf("light: %w", err)
	}
	dark, err := parse(c.Dark)
	if err != nil {
		return Manifest{}, fmt.Errorf("dark: %w", err)
	}
	toolbar := mix(light, white, 0.8)
	m := Manifest{ManifestVersion: 3, Name: namePrefix + name, Version: "1",
		Description: "The colour of " + name + "'s Chromes, made by claude-chrome."}
	m.Theme.Colors = map[string]RGB{
		"frame":                        light,
		"frame_inactive":               dark,
		"toolbar":                      toolbar,
		"tab_text":                     TextOn(toolbar),
		"tab_background_text":          TextOn(light),
		"bookmark_text":                TextOn(toolbar),
		"ntp_background":               mix(light, white, 0.9),
		"ntp_text":                     TextOn(mix(light, white, 0.9)),
		"omnibox_background":           white,
		"omnibox_text":                 black,
		"toolbar_button_icon":          TextOn(toolbar),
		"tab_background_text_inactive": TextOn(dark),
	}
	return m, nil
}

var slugRE = regexp.MustCompile(`[^a-z0-9]+`)

// Slug turns an email into a directory name: lower case, runs of other
// characters as one dash.
func Slug(email string) string {
	return strings.Trim(slugRE.ReplaceAllString(strings.ToLower(email), "-"), "-")
}

// CachedPack is the file Chrome writes into an unpacked theme's directory:
// the colours it built from the manifest. It reuses the file at every start
// without looking at the manifest again, so a changed manifest alone keeps
// the old colours (seen on Chrome 158).
const CachedPack = "Cached Theme.pak"

// Write writes m to dir/manifest.json, making dir; it leaves an identical
// file alone. changed reports whether it wrote.
//
// It removes Chrome's CachedPack when that was built from another manifest:
// when the manifest changed, and when the pack is older than the manifest
// (an earlier claude-chrome rewrote manifests and left the pack). The
// directory is shared by every Chrome of the account, and one may be running
// from it: that one keeps the colours it loaded (and the removed file, which
// it holds open) until it is next started, when Chrome builds the pack anew.
// A pack that cannot be removed is a *StalePack error; the manifest is
// then written all the same.
func Write(dir string, m Manifest) (changed bool, err error) {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return false, err
	}
	data = append(data, '\n')
	path := filepath.Join(dir, "manifest.json")
	pack := filepath.Join(dir, CachedPack)
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		mf, merr := os.Stat(path)
		pf, perr := os.Stat(pack)
		if merr == nil && perr == nil && pf.ModTime().Before(mf.ModTime()) {
			return false, dropPack(pack)
		}
		return false, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return false, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return false, err
	}
	return true, dropPack(pack)
}

// StalePack is Write's and Install's error when the manifest is written
// and as it should be, and only Chrome's CachedPack of other colours could
// not be removed: Chrome shows those until the file at Path is gone.
type StalePack struct {
	Path string
	Err  error
}

func (e *StalePack) Error() string { return e.Err.Error() }
func (e *StalePack) Unwrap() error { return e.Err }

func dropPack(pack string) error {
	if err := os.Remove(pack); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return &StalePack{Path: pack, Err: err}
	}
	return nil
}

// Unsafe is why a theme is not registered in a profile: Path, which Chrome
// would load the extension from at every start, is not the user's alone.
type Unsafe struct{ Path, Why string }

func (u *Unsafe) Error() string { return u.Path + " " + u.Why }

// owned checks that path (a directory, or else a regular file) belongs to
// uid and that neither its group nor everyone can write to it. It does not
// follow a link: path is one already resolved, or a file that must not be
// a link.
func owned(path string, uid int, dir bool) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if dir && !fi.IsDir() {
		return &Unsafe{path, "is not a directory"}
	}
	if !dir && !fi.Mode().IsRegular() {
		return &Unsafe{path, "is not a regular file"}
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != uid {
		owner := "an unknown user"
		if ok {
			owner = fmt.Sprintf("user %d", st.Uid)
		}
		return &Unsafe{path, fmt.Sprintf("belongs to %s, not to user %d", owner, uid)}
	}
	switch fi.Mode().Perm() & 0o022 {
	case 0o020:
		return &Unsafe{path, "can be written by its group"}
	case 0o002:
		return &Unsafe{path, "can be written by everyone"}
	case 0o022:
		return &Unsafe{path, "can be written by its group and by everyone"}
	}
	return nil
}

// CheckDirs checks that themes, the directory the themes are made in, and
// dir, one theme's own, are uid's alone: each, with symbolic links
// resolved (as Chrome resolves the path it loads from), is a directory that
// belongs to uid and that its group and everyone else cannot write to.
// Otherwise the error is an *Unsafe.
//
// The directories above themes are not checked: they are the user's home
// and data directories, which hold the Chrome profiles themselves.
func CheckDirs(themes, dir string, uid int) error {
	for _, d := range []string{themes, dir} {
		real, err := filepath.EvalSymlinks(d)
		if err != nil {
			return err
		}
		if err := owned(real, uid, true); err != nil {
			return err
		}
	}
	return nil
}

// Check is CheckDirs, and the same of dir's manifest.json, which must be a
// regular file and not a link. It is what makes a theme fit to be
// registered in a profile: Chrome reads the manifest of an unpacked
// extension from its directory at every start, so whoever can write it, or
// replace it, decides what the extension is, and a manifest that names a
// script makes it one with code. Another file in the directory is not part
// of the extension unless the manifest names it.
func Check(themes, dir string, uid int) error {
	if err := CheckDirs(themes, dir, uid); err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	return owned(filepath.Join(real, "manifest.json"), uid, false)
}

// Install writes m as the theme in dir, a directory of themes, and returns
// what Resolve says of it, for registering it in a profile. It makes the
// directories, and writes nothing into ones that are not uid's alone
// (CheckDirs); the manifest it leaves is m and is uid's alone (Check), else
// the error is an *Unsafe and the theme must not be registered. With a
// *StalePack error the path and ID are returned too.
func Install(themes, dir string, m Manifest, uid int) (path, id string, err error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	if err := CheckDirs(themes, dir, uid); err != nil {
		return "", "", err
	}
	var stale *StalePack
	if _, err := Write(dir, m); err != nil && !errors.As(err, &stale) {
		return "", "", err
	}
	if err := Check(themes, dir, uid); err != nil {
		return "", "", err
	}
	if path, id, err = Resolve(dir); err == nil && stale != nil {
		// The theme is fit to be registered; only its old colours stay.
		err = stale
	}
	return path, id, err
}

// namePrefix starts the name of every theme claude-chrome makes.
const namePrefix = "claude-chrome "

// Made is whether dir holds a manifest claude-chrome wrote: a theme, with
// exactly the keys NewManifest writes and its name. A manifest with any
// other key (a script, a permission) is not one.
func Made(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return false
	}
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return false
	}
	return strings.HasPrefix(m.Name, namePrefix) && len(m.Theme.Colors) > 0
}

// Resolve is the path Chrome knows an extension loaded unpacked from dir
// by, and the ID it gives it: the unpacked installer makes the path
// absolute with symlinks resolved (base::MakeAbsoluteFilePath), then
// crx_file::id_util::GenerateIdForPath hashes the path's bytes (on Linux, as
// they are: UTF-8) with SHA-256 and writes the first 16 bytes as 32 hex
// digits mapped 0-f to a-p. dir must exist.
func Resolve(dir string) (path, id string, err error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", "", err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", "", err
	}
	return real, IDForPath(real), nil
}

// ExtensionID is Resolve's ID.
func ExtensionID(dir string) (string, error) {
	_, id, err := Resolve(dir)
	return id, err
}

// IDForPath is GenerateIdForPath of an already absolute, resolved path.
func IDForPath(path string) string {
	sum := sha256.Sum256([]byte(path))
	h := hex.EncodeToString(sum[:16])
	out := make([]byte, len(h))
	for i := 0; i < len(h); i++ {
		c := h[i]
		if c <= '9' {
			out[i] = 'a' + c - '0'
		} else {
			out[i] = 'k' + c - 'a'
		}
	}
	return string(out)
}

// SeedID is what a profile names as its theme in use when it has Chrome's
// own colour theme, made from a seed colour (start --seed-colour writes
// it), and no extension.
const SeedID = "user_color_theme_id"

// Theme states.
const (
	OK      = "ok"
	Missing = "missing"
	// Seeded is missing on purpose: the profile has Chrome's seed colour
	// instead (SeedID), as start --seed-colour leaves it.
	Seeded = "missing (seed colour)"
)

// Status is OK when the profile in udd (its Default profile) has the
// extension with this ID registered and names it as the theme in use, else
// Missing, or Seeded when it names Chrome's seed colour. Both are needed:
// Chrome shows its default colours for a theme that is only named. It reads
// Preferences only, and does not look for the extension's files.
func Status(udd, id string) (string, error) {
	data, err := os.ReadFile(filepath.Join(udd, "Default", "Preferences"))
	if errors.Is(err, fs.ErrNotExist) {
		return Missing, nil
	}
	if err != nil {
		return "", err
	}
	var prefs struct {
		Extensions struct {
			Theme struct {
				ID string `json:"id"`
			} `json:"theme"`
			Settings map[string]json.RawMessage `json:"settings"`
		} `json:"extensions"`
	}
	if err := json.Unmarshal(data, &prefs); err != nil {
		return "", fmt.Errorf("%s: %w", filepath.Join(udd, "Default", "Preferences"), err)
	}
	if _, registered := prefs.Extensions.Settings[id]; registered && prefs.Extensions.Theme.ID == id {
		return OK, nil
	}
	if prefs.Extensions.Theme.ID == SeedID {
		return Seeded, nil
	}
	return Missing, nil
}
