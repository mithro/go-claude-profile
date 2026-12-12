# Bash completion for claude-profile, claude-chrome and the launchers that
# claude-profile setup links (claude-XXX), and for claude.
# Printed by: claude-profile completion bash
#
# Each function asks the program for the candidates (__complete), so the
# names it offers (profiles, sessions, Chromes) are always the current
# ones. A launcher is never run by its own name for this: under any name
# but claude-profile… the program starts Claude. claude-profile is the one
# set in _claude_profile_bin, else the one on PATH, else the package's.

# _claude_profile_words sets words and cword (local in the caller) to the
# words on the line up to the cursor's, with words that bash split at =, :
# and @ joined again: a profile may be called me@example.com. Words are
# joined where the line has no space between them. (bash-completion's
# _get_comp_words_by_ref -n =:@ is not used: it does not join at @, and
# this works without bash-completion.)
_claude_profile_words() {
    local line=${COMP_LINE:0:COMP_POINT} off=0 n=-1 i w gap
    words=()
    for ((i = 0; i <= COMP_CWORD; i++)); do
        w=${COMP_WORDS[i]}
        gap=0
        while ((off < ${#line})) && [[ ${line:off:1} == [[:space:]] ]]; do
            ((off++))
            gap=1
        done
        if ((n < 0 || gap)); then
            words[++n]=$w
        else
            words[n]+=$w
        fi
        ((off += ${#w}))
    done
    cword=$n
}

# _claude_profile_reply runs "$@" with the words on the line after it and
# turns its answer, one candidate per line, into COMPREPLY. __file__ and
# __dir__ ask for file and directory names. A failure offers nothing.
_claude_profile_reply() {
    local words cword
    _claude_profile_words
    COMPREPLY=()
    # What bash replaces is its own last word, which may be the end of
    # ours (example.com of me@example.com): the rest is taken off each
    # candidate.
    local raw=${COMP_WORDS[COMP_CWORD]} full=${words[cword]} prefix=
    if [[ $full == *"$raw" ]]; then
        prefix=${full%"$raw"}
    fi
    # A word begun with a quote is looked up without it.
    words[cword]=${full#[\"\']}
    local out
    out=$("$@" "${words[@]}" 2>/dev/null) || return 0
    local c q
    while IFS= read -r c; do
        case $c in
        __file__)
            compopt -o filenames 2>/dev/null
            mapfile -t -O "${#COMPREPLY[@]}" COMPREPLY < <(compgen -f -- "$raw")
            ;;
        __dir__)
            compopt -o filenames 2>/dev/null
            mapfile -t -O "${#COMPREPLY[@]}" COMPREPLY < <(compgen -d -- "$raw")
            ;;
        ?*)
            [[ $c == "$prefix"* ]] || continue
            printf -v q %q "${c#"$prefix"}"
            COMPREPLY+=("$q")
            ;;
        esac
    done <<<"$out"
    # A value goes straight after --flag= and PROPERTY=.
    if ((${#COMPREPLY[@]} == 1)) && [[ ${COMPREPLY[0]} == *= ]]; then
        compopt -o nospace 2>/dev/null
    fi
    return 0
}

_claude_profile_program() {
    local bin=${_claude_profile_bin:-$(type -P claude-profile)}
    printf '%s' "${bin:-/usr/bin/claude-profile}"
}

_claude_profile_complete() {
    _claude_profile_reply "$(_claude_profile_program)" __complete --
}

_claude_chrome_complete() {
    local bin=${_claude_chrome_bin:-$(type -P claude-chrome)}
    _claude_profile_reply "${bin:-/usr/bin/claude-chrome}" __complete --
}

# A launcher: claude, cc or claude-XXX. Its name says whose sessions
# --resume offers; claude-profile answers for it.
_claude_launcher_complete() {
    _claude_profile_reply "$(_claude_profile_program)" __complete-launcher "${1##*/}" --
}

complete -F _claude_profile_complete claude-profile
complete -F _claude_chrome_complete claude-chrome
complete -F _claude_launcher_complete claude
