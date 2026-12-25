package layers

// rule is how the values that two layers give for one key are put together.
type rule int

const (
	replace rule = iota // the later value is the whole value
	byEntry             // an object merged name by name
	set                 // a list that is the union of the layers' lists
)

// rules are the keys of each kind of file that are not replaced. In a
// pattern "*" stands for any one name.
var rules = map[Kind][]struct {
	pattern []string
	rule    rule
}{
	Settings: {
		{[]string{"env"}, byEntry},
		{[]string{"enabledPlugins"}, byEntry},
		{[]string{"extraKnownMarketplaces"}, byEntry},
		{[]string{"modelSettings"}, byEntry},
		{[]string{"modelSettings", "*"}, byEntry},
		{[]string{"sandbox"}, byEntry},
		{[]string{"permissions"}, byEntry},
		{[]string{"hooks"}, byEntry},
		{[]string{"permissions", "allow"}, set},
		{[]string{"permissions", "deny"}, set},
		{[]string{"permissions", "ask"}, set},
		{[]string{"permissions", "additionalDirectories"}, set},
		{[]string{"deniedMcpServers"}, set},
		{[]string{"allowedMcpServers"}, set},
		{[]string{"enabledMcpjsonServers"}, set},
		{[]string{"disabledMcpjsonServers"}, set},
		// The matcher groups of one hook event.
		{[]string{"hooks", "*"}, set},
	},
	Global: {
		{[]string{"mcpServers"}, byEntry},
	},
}

// ruleFor is the rule of the key at path in a file of the kind.
func ruleFor(kind Kind, path []string) rule {
next:
	for _, r := range rules[kind] {
		if len(r.pattern) != len(path) {
			continue
		}
		for i, name := range r.pattern {
			if name != "*" && name != path[i] {
				continue next
			}
		}
		return r.rule
	}
	return replace
}

// IsSet reports whether the key at path is a list merged as a set.
func IsSet(kind Kind, path []string) bool {
	return ruleFor(kind, path) == set
}

// IsByEntry reports whether the key at path is an object merged name by
// name.
func IsByEntry(kind Kind, path []string) bool {
	return ruleFor(kind, path) == byEntry
}

// Unit is the key nearest to path, at it or above it, that has a value of
// its own to the merge rules: one that is replaced as a whole, a set, or an
// object merged name by name that path itself names. A file that held only a
// part of such a value would give that part for all of it.
func Unit(kind Kind, path []string) []string {
	for i := 1; i < len(path); i++ {
		if ruleFor(kind, path[:i]) != byEntry {
			return path[:i:i]
		}
	}
	return path
}
