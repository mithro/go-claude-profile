# Bash completion for claude-profile, claude-chrome and the launchers that
# claude-profile setup links (claude-XXX), and for claude.
# Printed by: claude-profile completion bash
#
# Each function asks the program for the candidates (__complete), so the
# names it offers (profiles, sessions, Chromes) are always the current
# ones. A launcher is never run by its own name for this: under any name
# but claude-profile… the program starts Claude. claude-profile is the one
# on PATH, else the package's; for a launcher, the one a file of setup
# install's set in _claude_launcher_bin, while it is there.

# _claude_profile_line reads the line up to the cursor as bash and readline
# do, and sets, in the caller's locals:
#   words   the words, with their quotes and backslashes taken out (the
#           last is the one being completed): what the program is given;
#   prefix  the start of the last word that readline does not replace: up
#           to the last break character in it ($COMP_WORDBREAKS: = and :
#           by default), and up to before it for @, which bash keeps in
#           the text it replaces (of me@ex, "me"); up to an open quote;
#   quote   the quote the last word is open in, if any;
#   target  1 when the last word is a redirection's target (> FILE, 2>FILE,
#           < FILE, >> FILE, …): it completes file names. A redirection
#           and its target are left out of words: they are no argument.
#           <(…) and >(…) are no redirection but (part of) a word.
# COMP_WORDS is not used: bash splits it at the break characters, and its
# last word is not always what readline replaces.
_claude_profile_line() {
    local line=${COMP_LINE:0:COMP_POINT} breaks=${COMP_WORDBREAKS-$' \t\n"\'@><=;|&(:'}
    local i c n=${#line} w= inword=0 esc=0 qprefix=
    local quoted=0 depth=0 # a quote or \ in the word; ( open in its <(…)
    words=() prefix= quote= target=0
    for ((i = 0; i < n; i++)); do
        c=${line:i:1}
        if ((esc == 1)); then
            esc=0
            w+=$c
            continue
        fi
        if ((esc == 2)); then
            # In "…", a backslash quotes only $ ` " \.
            esc=0
            [[ $c == [\$\`\"\\] ]] || w+='\'
            w+=$c
            continue
        fi
        case $quote in
        "'")
            if [[ $c == "'" ]]; then quote=; else w+=$c; fi
            continue
            ;;
        '"')
            case $c in
            '\') esc=2 ;;
            '"') quote= ;;
            *) w+=$c ;;
            esac
            continue
            ;;
        esac
        if ((depth)) || [[ ${line:i:2} == [\<\>]\( ]]; then
            # Inside <(…), spaces and operators are the word's too.
            case $c in
            '(') ((depth++)) ;;
            ')') ((depth--)) ;;
            [\<\>[:space:]])
                w+=$c
                if ((!depth)); then
                    w+='(' depth=1 inword=1
                    ((i++))
                fi
                prefix=$w
                continue
                ;;
            esac
        fi
        case $c in
        [[:space:]])
            if ((inword)); then
                # A redirection's target is no argument.
                ((target)) || words+=("$w")
                w= inword=0 target=0 quoted=0
            fi
            prefix=
            continue
            ;;
        [\<\>])
            # A redirection: its operator (with the descriptor before it,
            # 2>, and the rest of it, >> >| >& <> <<) and the word after it.
            # Before it, a word of its own ends (a>b, "2">b).
            if ((inword)) && { ((quoted)) || [[ ! $w =~ ^[0-9]+$ ]]; }; then
                ((target)) || words+=("$w")
            fi
            while ((i + 1 < n)) && [[ ${line:i+1:1} == [\<\>\|\&] ]]; do
                ((i++))
            done
            w= inword=0 target=1 quoted=0 prefix=
            continue
            ;;
        '\') esc=1 quoted=1 ;;
        "'" | '"')
            quote=$c quoted=1
            qprefix=$w
            ;;
        *)
            w+=$c
            if [[ $breaks == *"$c"* ]]; then
                if [[ $c == [@\$] ]]; then prefix=${w%?}; else prefix=$w; fi
            fi
            ;;
        esac
        inword=1
    done
    words+=("$w")
    if [[ $quote ]]; then
        prefix=$qprefix
    fi
}

# _claude_profile_reply runs "$@" with the words on the line after it and
# turns its answer, one candidate per line, into COMPREPLY: each without
# the prefix readline keeps, and quoted as the word is (backslashes, or
# nothing inside an open quote, which readline closes). __file__ and
# __dir__ ask for file and directory names. A failure offers nothing.
_claude_profile_reply() {
    local words prefix quote target
    _claude_profile_line
    COMPREPLY=()
    if ((target)); then
        # A redirection's target: file names, the whole word being one
        # (less what readline keeps of it); the program is not asked.
        local f cur=${words[${#words[@]} - 1]}
        compopt -o filenames 2>/dev/null
        while IFS= read -r f; do
            [[ $f == "$prefix"* ]] || continue
            if [[ $prefix && -d $f ]]; then
                # readline looks for the name without the prefix, and
                # would not see that it is a directory.
                f+=/
                compopt -o nospace 2>/dev/null
            fi
            COMPREPLY+=("${f#"$prefix"}")
        done < <(compgen -f -- "$cur")
        return 0
    fi
    local out
    out=$("$@" "${words[@]}" 2>/dev/null) || return 0
    local c r rest=${words[${#words[@]} - 1]#"$prefix"} n=0 last=
    while IFS= read -r c; do
        case $c in
        __file__ | __dir__)
            compopt -o filenames 2>/dev/null
            if [[ $c == __file__ ]]; then
                mapfile -t -O "${#COMPREPLY[@]}" COMPREPLY < <(compgen -f -- "$rest")
            else
                mapfile -t -O "${#COMPREPLY[@]}" COMPREPLY < <(compgen -d -- "$rest")
            fi
            ;;
        ?*)
            [[ $c == "$prefix"* ]] || continue
            r=${c#"$prefix"}
            case $quote in
            "'")
                # A ' ends the quote, is quoted, and opens it again.
                r=${r//\'/\'\\\'\'}
                ;;
            '"')
                r=${r//\\/\\\\}
                r=${r//\"/\\\"}
                r=${r//\$/\\\$}
                r=${r//\`/\\\`}
                ;;
            *)
                [[ $r ]] && printf -v r %q "$r"
                ;;
            esac
            COMPREPLY+=("$r")
            ((n++))
            last=$c
            ;;
        esac
    done <<<"$out"
    # A value goes straight after --flag= and PROPERTY=.
    if ((n == 1)) && [[ $last == *= ]]; then
        compopt -o nospace 2>/dev/null
    fi
    return 0
}

_claude_profile_program() {
    local bin
    bin=$(type -P claude-profile)
    printf '%s' "${bin:-/usr/bin/claude-profile}"
}

_claude_profile_complete() {
    _claude_profile_reply "$(_claude_profile_program)" __complete --
}

_claude_chrome_complete() {
    local bin
    bin=$(type -P claude-chrome)
    _claude_profile_reply "${bin:-/usr/bin/claude-chrome}" __complete --
}

# A launcher: claude, cc or claude-XXX. Its name says whose sessions
# --resume offers; claude-profile answers for it.
_claude_launcher_complete() {
    local bin=${_claude_launcher_bin-}
    [[ $bin && -x $bin ]] || bin=$(_claude_profile_program)
    _claude_profile_reply "$bin" __complete-launcher "${1##*/}" --
}

complete -F _claude_profile_complete claude-profile
complete -F _claude_chrome_complete claude-chrome
complete -F _claude_launcher_complete claude
