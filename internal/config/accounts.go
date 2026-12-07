package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mithro/go-claude-profile/internal/colour"
)

// Account is one entry of "accounts": an email string, or an object with
// the email and an optional colour. The email is stored trimmed.
type Account struct {
	Email string
	Color *colour.Colour // nil when the account has no configured colour
}

// Accounts is the "accounts" list.
type Accounts []Account

// UnmarshalJSON decodes each entry as "email" or {"email", "color"},
// rejecting unknown keys in the object as the rest of the file does, and
// names the entry's index in every error.
func (as *Accounts) UnmarshalJSON(data []byte) error {
	var raws []json.RawMessage
	if err := json.Unmarshal(data, &raws); err != nil {
		return err
	}
	out := make(Accounts, len(raws))
	for i, raw := range raws {
		a, err := decodeAccount(raw)
		if err != nil {
			return fmt.Errorf("accounts[%d]: %w", i, err)
		}
		out[i] = a
	}
	*as = out
	return nil
}

func decodeAccount(raw json.RawMessage) (Account, error) {
	t := bytes.TrimSpace(raw)
	switch {
	case len(t) > 0 && t[0] == '"':
		var email string
		if err := json.Unmarshal(t, &email); err != nil {
			return Account{}, err
		}
		return Account{Email: strings.TrimSpace(email)}, nil
	case len(t) > 0 && t[0] == '{':
		var obj struct {
			Email string         `json:"email"`
			Color *colour.Colour `json:"color"`
		}
		dec := json.NewDecoder(bytes.NewReader(t))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&obj); err != nil {
			return Account{}, err
		}
		return Account{Email: strings.TrimSpace(obj.Email), Color: obj.Color}, nil
	}
	return Account{}, fmt.Errorf(`must be an email string or {"email", "color"}`)
}

// AccountEmails lists the configured accounts' emails, in file order.
func (f *File) AccountEmails() []string {
	out := make([]string, 0, len(f.Accounts))
	for _, a := range f.Accounts {
		out = append(out, a.Email)
	}
	return out
}

func (f *File) validateAccounts() error {
	first := map[string]int{}
	for i, a := range f.Accounts {
		if a.Email == "" {
			return fmt.Errorf("accounts[%d]: email is required", i)
		}
		key := strings.ToLower(a.Email)
		if j, ok := first[key]; ok {
			return fmt.Errorf("accounts[%d] and accounts[%d] are both %s; list each account once", j, i, key)
		}
		first[key] = i
		if a.Color != nil {
			if err := a.Color.Validate(); err != nil {
				return fmt.Errorf("accounts[%d].color: %w", i, err)
			}
			// The reserved colour is how an account without a colour is
			// shown: a configured account in it would look unconfigured.
			if err := a.Color.CheckNotReserved(); err != nil {
				return fmt.Errorf("accounts[%d].color (%s): %w; choose another colour, or remove \"color\" to leave the account without one", i, a.Email, err)
			}
		}
	}
	return nil
}

// IsUnknownField reports whether err is, or quotes, the loader rejecting a
// key it does not know: the sign of a config written for a newer
// claude-profile, or a typo. It matches the message, so it still works after
// the error has been re-formatted with %v.
func IsUnknownField(err error) bool {
	_, ok := UnknownField(err)
	return ok
}

// UnknownField returns the key named by an unknown-field error.
func UnknownField(err error) (string, bool) {
	if err == nil {
		return "", false
	}
	_, rest, ok := strings.Cut(err.Error(), "json: unknown field ")
	if !ok {
		return "", false
	}
	if key, _, ok := strings.Cut(strings.TrimPrefix(rest, `"`), `"`); ok {
		return key, true
	}
	return "", true
}
