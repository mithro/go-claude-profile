package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mithro/go-claude-profile/internal/colour"
)

// Account is one entry of "accounts": an email string, or an object with
// the email and an optional colour.
type Account struct {
	Email string
	Color *colour.Colour // nil when the account has no configured colour
}

// UnmarshalJSON accepts "email" or {"email", "color"}, rejecting unknown
// keys in the object as the rest of the file does.
func (a *Account) UnmarshalJSON(data []byte) error {
	if t := bytes.TrimSpace(data); len(t) > 0 && t[0] == '"' {
		*a = Account{}
		return json.Unmarshal(t, &a.Email)
	}
	var raw struct {
		Email string         `json:"email"`
		Color *colour.Colour `json:"color"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return fmt.Errorf("accounts: %w", err)
	}
	*a = Account{Email: raw.Email, Color: raw.Color}
	return nil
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
	for i, a := range f.Accounts {
		if a.Email == "" {
			return fmt.Errorf("accounts[%d]: email is required", i)
		}
		if a.Color != nil {
			if err := a.Color.Validate(); err != nil {
				return fmt.Errorf("accounts[%d].color: %w", i, err)
			}
		}
	}
	return nil
}

// IsUnknownField reports whether err is, or quotes, the loader rejecting a
// key it does not know: the sign of a config written for a newer
// claude-profile. It matches the message, so it still works after the error
// has been re-formatted with %v.
func IsUnknownField(err error) bool {
	return err != nil && strings.Contains(err.Error(), "json: unknown field ")
}
