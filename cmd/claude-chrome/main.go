// claude-chrome finds and runs the Chromes that Claude Code drives through
// the Claude in Chrome extension. It is Linux-only: it relies on /proc.

//go:build linux

package main

import (
	"os"

	"github.com/mithro/go-claude-profile/internal/chromecli"
)

func main() { os.Exit(chromecli.Run(os.Args[1:], chromecli.OSDeps())) }
