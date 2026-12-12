package cli

import "github.com/mithro/go-claude-profile/internal/completion"

// Claude Code 2.1.346's commands and flags, kept by hand; also in
// mithro/rcfiles bash/include/claude-completion. Nothing reads
// claude --help: bring this up to date from a new version's --help, and
// each subcommand's, and the rcfiles copy with it.

// claudeModels are what --model and its kin take: the aliases, then the
// current models' full names.
var claudeModels = []string{"sonnet", "opus", "haiku", "fable",
	"claude-fable-5-2", "claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5"}

var (
	claudePermissionModes = []string{"acceptEdits", "auto", "bypassPermissions", "manual", "dontAsk", "plan"}
	claudeEfforts         = []string{"low", "medium", "high", "xhigh", "max"}
	claudeSettingSources  = []string{"user", "project", "local", "user,project", "user,project,local", "project,local"}
	claudeScopes          = []string{"local", "user", "project"}
	claudePluginScopes    = []string{"user", "project", "local"}
)

// cflag is one of Claude's flags. kind is what its value names (None and
// no words: it takes no value); opt makes the value optional, many lets it
// repeat as <values...> does.
type cflag struct {
	names     []string
	takes     bool
	kind      completion.Kind
	words     []string
	opt, many bool
	eq        bool
}

func (f cflag) flag() completion.Flag {
	fl := completion.Flag{Names: f.names, Optional: f.opt, Many: f.many, EqOnly: f.eq}
	if f.takes {
		fl.Value = &completion.Arg{Kind: f.kind, Words: f.words}
	}
	return fl
}

// Shorthands: a flag with no value, one with a value of a kind, one with
// fixed values.
func cb(names ...string) cflag { return cflag{names: names} }
func cv(k completion.Kind, names ...string) cflag {
	return cflag{names: names, takes: true, kind: k}
}
func cw(words []string, names ...string) cflag {
	return cflag{names: names, takes: true, kind: completion.Words, words: words}
}
func copt(f cflag) cflag  { f.opt = true; return f }
func cmany(f cflag) cflag { f.many = true; return f }
func ceq(f cflag) cflag   { f.eq = true; return f }

// ccmd is one of Claude's commands; every one takes -h and --help. It is
// Lenient: this table is kept by hand, so a flag it lacks is passed over.
func ccmd(name string, flags ...cflag) completion.Cmd {
	c := completion.Cmd{Name: name, Lenient: true, Flags: []completion.Flag{cb("-h", "--help").flag()}}
	for _, f := range flags {
		c.Flags = append(c.Flags, f.flag())
	}
	return c
}

func withAliases(c completion.Cmd, aliases ...string) completion.Cmd { c.Aliases = aliases; return c }
func withArgs(c completion.Cmd, kinds ...completion.Kind) completion.Cmd {
	c.Args = argsOf(kinds...)
	return c
}
func withWords(c completion.Cmd, words ...string) completion.Cmd {
	c.Args = []completion.Arg{{Kind: completion.Words, Words: words}}
	return c
}

// withSubs adds the subcommands, and commander's help.
func withSubs(c completion.Cmd, subs ...completion.Cmd) completion.Cmd {
	c.Subs = append(subs, ccmd("help"))
	return c
}

// claudeTable is Claude Code's commands for completion: what claude, cc
// and claude-XXX complete, and run after --.
func claudeTable() completion.Cmd {
	const (
		N = completion.None
		F = completion.File
		D = completion.Dir
		S = completion.Session
	)
	scope := cw(claudeScopes, "-s", "--scope")
	pluginScope := cw(claudePluginScopes, "-s", "--scope")
	root := ccmd("claude",
		cmany(cv(D, "--add-dir")),
		cv(N, "--agent"),
		cv(N, "--agents"),
		cb("--allow-account-switch"),
		cb("--allow-dangerously-skip-permissions"),
		cmany(cv(N, "--allowedTools", "--allowed-tools")),
		cv(N, "--append-system-prompt"),
		cw([]string{"auto"}, "--autocompact"),
		cb("--ax-screen-reader"),
		cb("--bg", "--background"),
		cb("--bare"),
		cmany(cv(N, "--betas")),
		cb("--brief"),
		cb("--chrome"),
		copt(cv(N, "--cloud")),
		cb("-c", "--continue"),
		cb("--dangerously-skip-permissions"),
		copt(cv(N, "-d", "--debug")),
		cv(F, "--debug-file"),
		cb("--desktop"),
		cb("--disable-slash-commands"),
		cmany(cv(N, "--disallowedTools", "--disallowed-tools")),
		cw(claudeEfforts, "--effort"),
		cv(N, "--environment"),
		cb("--exclude-dynamic-system-prompt-sections"),
		cw(claudeModels, "--fallback-model"),
		cmany(cv(N, "--file")),
		cb("--fork-session"),
		cb("--forward-subagent-text"),
		copt(cv(N, "--from-pr")),
		cb("--ide"),
		cb("--include-hook-events"),
		cb("--include-partial-messages"),
		cw([]string{"text", "stream-json"}, "--input-format"),
		cv(N, "--json-schema"),
		cv(N, "--max-budget-usd"),
		cmany(cv(F, "--mcp-config")),
		cw(claudeModels, "--model"),
		cv(N, "-n", "--name"),
		cb("--no-chrome"),
		cb("--no-session-persistence"),
		cw([]string{"text", "json", "stream-json"}, "--output-format"),
		cw(claudePermissionModes, "--permission-mode"),
		cw([]string{"host", "none"}, "--permission-prompts"),
		cv(F, "--plugin-dir"),
		cv(N, "--plugin-url"),
		cb("-p", "--print"),
		copt(cw([]string{"true", "false", "1", "0", "yes", "no", "on", "off"}, "--prompt-suggestions")),
		copt(cv(N, "--remote-control")),
		cv(N, "--remote-control-session-name-prefix"),
		cb("--replay-user-messages"),
		cb("--restricted"),
		copt(cv(S, "-r", "--resume")),
		cb("--safe-mode"),
		cv(N, "--session-id"),
		cw(claudeSettingSources, "--setting-sources"),
		cv(F, "--settings"),
		cb("--strict-mcp-config"),
		cv(N, "--system-prompt"),
		cw([]string{"on", "off"}, "--system-prompt-snapshot"),
		copt(cv(N, "--teleport")),
		ceq(cw([]string{"classic"}, "--tmux")),
		cmany(cv(N, "--tools")),
		cb("--verbose"),
		cb("-v", "--version"),
		copt(cv(N, "-w", "--worktree")),
	)
	marketplace := withSubs(ccmd("marketplace"),
		ccmd("add", cb("--claudeai"), cb("--json"), cw(claudePluginScopes, "--scope"), cmany(cv(N, "--sparse"))),
		ccmd("list", cb("--json")),
		withAliases(ccmd("remove", cb("--json"), cw(claudePluginScopes, "--scope")), "rm"),
		ccmd("update", cb("--json")),
	)
	eval := withSubs(ccmd("eval",
		cw([]string{"none", "with-without"}, "--ablation"),
		cb("--allow-real-servers"),
		cmany(cv(N, "--allow-tools")),
		cv(N, "--case"),
		cv(N, "-j", "--concurrency"),
		cmany(cv(N, "--disallow-tools")),
		cv(N, "--eval-dir"),
		copt(cv(F, "--json")),
		cw(claudeModels, "--judge-model"),
		cb("--keep-temp"),
		cv(N, "--max-cost-usd"),
		cw([]string{"record", "off"}, "--mocks"),
		cw(claudeModels, "--model"),
		cb("--no-publish"),
		cb("--no-scaffold"),
		cv(D, "--output-dir"),
		cb("--publish-report"),
		cv(F, "--report"),
		cv(N, "--runs"),
		cb("--scaffold"),
		cmany(cv(N, "--tag")),
		cv(N, "--threshold"),
		cb("--trust-plugin"),
		cb("--verbose"),
	), ccmd("init", cb("--bare"), cv(N, "--eval-dir"), cb("-i", "--interactive")))
	acceptCommand := cv(N, "--accept-command")
	plugin := withAliases(withSubs(ccmd("plugin"),
		ccmd("configure", cb("--json"), cb("--values-stdin")),
		ccmd("details"),
		ccmd("disable", cb("-a", "--all"), cb("--json"), pluginScope),
		ccmd("enable", cb("--json"), pluginScope),
		eval,
		withAliases(ccmd("init", cv(N, "--author"), cv(N, "--author-email"), cv(N, "--description"), cb("-f", "--force"),
			cmany(cw([]string{"skills", "agents", "hooks", "mcp", "lsp", "output-style", "channel"}, "--with"))), "new"),
		withAliases(ccmd("install", acceptCommand, cv(N, "--config"), cb("--json"), cv(N, "--marketplace"), pluginScope,
			cb("-y", "--yes")), "i"),
		ccmd("list", cb("--available"), copt(cv(N, "--data-size")), cb("--json")),
		marketplace,
		withAliases(ccmd("prune", cb("--dry-run"), pluginScope, cb("-y", "--yes")), "autoremove"),
		ccmd("restore-set-aside", cb("--discard")),
		withArgs(ccmd("tag", cb("--dry-run"), cb("-f", "--force"), cv(N, "-m", "--message"), cb("--push"), cv(N, "--remote")), D),
		withArgs(ccmd("test"), D),
		withAliases(ccmd("uninstall", cb("--json"), cb("--keep-data"), cb("--prune"), pluginScope, cb("-y", "--yes")), "remove"),
		ccmd("update", acceptCommand, cb("--json"), cw([]string{"user", "project", "local", "managed"}, "-s", "--scope"),
			cb("-y", "--yes")),
		withArgs(ccmd("validate", cb("--json"), cw([]string{"directory"}, "--profile"), cb("--strict")), F),
	), "plugins")
	root.Args = argsOf(N) // the prompt
	// claude has no help command: claude help is a prompt.
	root.Subs = []completion.Cmd{
		withArgs(ccmd("accept-program"), F),
		ccmd("agents",
			cmany(cv(D, "--add-dir")),
			cv(N, "--agent"),
			cb("--all"),
			cb("--allow-dangerously-skip-permissions"),
			cv(D, "--cwd"),
			cb("--dangerously-skip-permissions"),
			cw(claudeEfforts, "--effort"),
			cb("--json"),
			cv(F, "--mcp-config"),
			cw(claudeModels, "--model"),
			cw(claudePermissionModes, "--permission-mode"),
			cv(F, "--plugin-dir"),
			cb("--restricted"),
			cw(claudeSettingSources, "--setting-sources"),
			cv(F, "--settings"),
			cb("--strict-mcp-config"),
		),
		ccmd("attach"),
		withSubs(ccmd("auth"),
			ccmd("login", cb("--claudeai"), cb("--console"), cv(N, "--email"), cb("--sso")),
			ccmd("logout"),
			ccmd("status", cb("--json"), cb("--text")),
		),
		withSubs(ccmd("auto-mode"),
			ccmd("config"),
			ccmd("critique", cw(claudeModels, "--model")),
			ccmd("defaults", cv(N, "--label")),
			ccmd("reset", cb("-y", "--yes")),
		),
		ccmd("doctor"),
		ccmd("gateway", cmany(cw([]string{"config"}, "--check")), cv(F, "--config")),
		withWords(ccmd("import", cb("--dry-run"), cb("--yes")), "codex", "gemini", "cursor"),
		withWords(ccmd("install", cb("--force")), "stable", "latest"),
		ccmd("logs"),
		withSubs(ccmd("mcp"),
			ccmd("add", cv(N, "--callback-port"), cv(N, "--client-id"), cb("--client-secret"), cmany(cv(N, "-e", "--env")),
				cmany(cv(N, "-H", "--header")), scope, cw([]string{"stdio", "sse", "http"}, "-t", "--transport"), cb("--web")),
			ccmd("add-from-claude-desktop", scope),
			ccmd("add-json", cb("--client-secret"), scope),
			ccmd("get"),
			ccmd("list"),
			ccmd("login", cb("--no-browser")),
			ccmd("logout"),
			ccmd("remove", scope),
			ccmd("reset-project-choices"),
			ccmd("serve", cb("-d", "--debug"), cb("--verbose")),
		),
		plugin,
		withArgs(ccmd("purge", cb("--all"), cb("--dry-run"), cb("-i", "--interactive"), cb("-y", "--yes")), D),
		ccmd("respawn", cb("--all")),
		ccmd("rm", cv(N, "--discard-unpushed"), cv(N, "--force-remove-worktree")),
		ccmd("setup-token"),
		withAliases(ccmd("stop"), "kill"),
		ccmd("ultrareview", cb("--json"), cb("--no-post"), cb("--post"), cv(N, "--timeout"), cb("--trust-workspace")),
		withAliases(ccmd("update"), "upgrade"),
	}
	return root
}
