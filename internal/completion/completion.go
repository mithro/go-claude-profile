// Package completion works out what a Tab completes on a command line: the
// candidates for the word being typed, from a table of commands and a
// source of the names that change (profiles, sessions, Chromes). It reads
// nothing itself; the bash script that calls it (claude-profile
// completion bash) turns the answer into COMPREPLY.
package completion

import (
	"slices"
	"strings"
)

// Kind is what an argument or a flag's value names.
type Kind int

// The kinds of argument. File and Dir are completed by the shell itself:
// Complete answers FileMarker or DirMarker for them.
const (
	None Kind = iota
	Profile
	Config
	Account
	Session
	Chrome
	ListedFile // a file that a profile's lists name, as they write it
	File
	Dir
	Words
)

// The answers that ask the shell to complete a file or a directory name.
const (
	FileMarker = "__file__"
	DirMarker  = "__dir__"
)

// Arg is one argument: Words when Kind is Words.
type Arg struct {
	Kind  Kind
	Words []string
}

// Flag is one flag under all its names. A nil Value is a flag that takes
// no value. With Optional, the value may be left out: a word that starts
// with - after it is the next flag. With Many, every word after the value
// up to the next flag is another value (Claude Code's <dirs...>). With
// EqOnly, the value is given only after = (--tmux=classic): the flag alone
// takes no value, and the word after it is not one.
type Flag struct {
	Names    []string
	Value    *Arg
	Optional bool
	Many     bool
	EqOnly   bool
}

// Cmd is a command: its flags, its positional arguments (Args in order,
// then Rest for every one after them) and its subcommands, which are
// offered where the first positional argument goes. A Hidden command is
// not offered but is completed once typed (color, the other spelling of
// colour). Aliases are offered as well as Name. With Pass, the words after
// -- or after the first positional argument are a command line of Pass
// (run's Claude arguments). With FlagsFirst, flags come only before the
// first positional argument, as Go's flag package parses them: every word
// after it is an argument. A flag the command does not take ends
// completion, as it ends the command with an error, unless the command is
// Lenient: then it is passed over as a flag without a value (a table kept
// by hand, Claude Code's, may lack a newer flag, and short flags may be run
// together).
type Cmd struct {
	Name       string
	Aliases    []string
	Hidden     bool
	FlagsFirst bool
	Lenient    bool
	Flags      []Flag
	Args       []Arg
	Rest       *Arg
	Subs       []Cmd
	Pass       *Cmd
}

// Source gives the names of a kind that change: profiles, configs,
// accounts, sessions, Chromes and listed files.
type Source interface {
	Names(k Kind) []string
}

func (c *Cmd) flag(name string) *Flag {
	for i := range c.Flags {
		if slices.Contains(c.Flags[i].Names, name) {
			return &c.Flags[i]
		}
	}
	return nil
}

func (c *Cmd) sub(name string) *Cmd {
	for i := range c.Subs {
		if c.Subs[i].Name == name || slices.Contains(c.Subs[i].Aliases, name) {
			return &c.Subs[i]
		}
	}
	return nil
}

// arg is the argument at position pos, nil past the last.
func (c *Cmd) arg(pos int) *Arg {
	if pos < len(c.Args) {
		return &c.Args[pos]
	}
	return c.Rest
}

// Complete returns the candidates for words[cword], the word being typed;
// words[0] is the program. They are sorted, without duplicates, and each
// starts with the word typed (but FileMarker and DirMarker, which are
// answered alone).
func Complete(root Cmd, words []string, cword int, src Source) []string {
	if cword < 1 || cword >= len(words) {
		return nil
	}
	cur := words[cword]
	cmd := &root
	pos := 0
	afterDD := false
	var pending, many *Flag
	for i := 1; i < cword; i++ {
		w := words[i]
		if pending != nil {
			f := pending
			pending = nil
			if !f.Optional || !isFlag(w) {
				if f.Many {
					many = f
				}
				continue
			}
		}
		if afterDD {
			pos++
			continue
		}
		if w == "--" {
			if cmd.Pass != nil {
				return Complete(*cmd.Pass, words[i:], cword-i, src)
			}
			afterDD = true
			continue
		}
		if isFlag(w) {
			many = nil
			name, _, hasValue := strings.Cut(w, "=")
			f := cmd.flag(name)
			if f == nil {
				if cmd.Lenient {
					continue
				}
				return nil
			}
			if f.Value != nil && !hasValue && !f.EqOnly {
				pending = f
			}
			continue
		}
		if many != nil {
			continue
		}
		if pos == 0 {
			if s := cmd.sub(w); s != nil {
				cmd = s
				continue
			}
			if cmd.Pass != nil {
				return Complete(*cmd.Pass, words[i-1:], cword-i+1, src)
			}
		}
		pos++
		if cmd.FlagsFirst {
			afterDD = true // what follows is arguments only
		}
	}

	if pending != nil && !(pending.Optional && strings.HasPrefix(cur, "-")) {
		return values(pending.Value, "", cur, src)
	}
	if afterDD {
		return values(cmd.arg(pos), "", cur, src)
	}
	if strings.HasPrefix(cur, "-") {
		name, val, hasValue := strings.Cut(cur, "=")
		if hasValue {
			if f := cmd.flag(name); f != nil && f.Value != nil {
				return values(f.Value, name+"=", val, src)
			}
			return nil
		}
		var out []string
		for _, f := range cmd.Flags {
			out = append(out, f.Names...)
		}
		if cmd.Pass != nil {
			out = append(out, "--")
		}
		return matching(out, cur)
	}
	if many != nil {
		return values(many.Value, "", cur, src)
	}
	var out []string
	if pos == 0 {
		if len(cmd.Subs) > 0 {
			for _, s := range cmd.Subs {
				if !s.Hidden {
					out = append(out, s.Name)
					out = append(out, s.Aliases...)
				}
			}
		} else if cmd.Pass != nil {
			return Complete(*cmd.Pass, words[cword-1:], 1, src)
		}
	}
	if a := cmd.arg(pos); a != nil {
		vs := values(a, "", cur, src)
		if len(vs) == 1 && (vs[0] == FileMarker || vs[0] == DirMarker) && len(out) == 0 {
			return vs
		}
		out = append(out, vs...)
	}
	return matching(out, cur)
}

// isFlag reports whether w is a flag: it starts with - and is not - alone
// (standard input) or --.
func isFlag(w string) bool { return strings.HasPrefix(w, "-") && w != "-" && w != "--" }

// values are the candidates for a's value typed so far as cur, each after
// prefix (--flag=).
func values(a *Arg, prefix, cur string, src Source) []string {
	if a == nil {
		return nil
	}
	var vs []string
	switch a.Kind {
	case None:
		return nil
	case File:
		return []string{FileMarker}
	case Dir:
		return []string{DirMarker}
	case Words:
		vs = a.Words
	default:
		if src != nil {
			vs = src.Names(a.Kind)
		}
	}
	out := matching(vs, cur)
	for i := range out {
		out[i] = prefix + out[i]
	}
	return out
}

// matching are the words that start with cur, sorted, without duplicates.
func matching(words []string, cur string) []string {
	var out []string
	for _, w := range words {
		if w != "" && strings.HasPrefix(w, cur) {
			out = append(out, w)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
