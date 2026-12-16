//go:build ghostty

package termemu

// The observed shell sends only allowlisted categories through semantic prompt
// markers. One prompt cycle can contain a pipeline or a compound command.
const observedBashRC = `
unset HISTFILE
PS1='[observe] \w $ '
__gym_group=
__gym_before() {
    [[ -z $__gym_group && $BASH_COMMAND != __gym_prompt && $BASH_COMMAND != __gym_suggest ]] || return 0
    case ${BASH_COMMAND%%[[:space:]]*} in
        cat|head|tail|less|more|ls|pwd|file|stat|wc) __gym_group=inspect ;;
        grep|rg|find|cut) __gym_group=filter ;;
        awk|sed|sort|uniq|jq|tr|paste) __gym_group=transform ;;
        vi|vim|nvim|nano|emacs) __gym_group=edit ;;
        *) __gym_group=other ;;
    esac
    printf '\033]133;C;cmdline_url=gym-%s\007' "$__gym_group" >&2
}
__gym_prompt() {
    local code=$?
    if [[ -n $__gym_group ]]; then
        printf '\033]133;D;%d\007' "$code" >&2
        __gym_group=
    fi
    return "$code"
}
PROMPT_COMMAND=__gym_prompt
trap '__gym_before' DEBUG
`

func observedGroup(marker string) string {
	switch marker {
	case "gym-inspect", "gym-filter", "gym-transform", "gym-edit", "gym-other":
		return marker[4:]
	}
	return ""
}

// Readline owns insertion. Never evaluate the proposal or accept the line.
const suggestionRC = `
__gym_suggest() {
    local line
    [[ -z $READLINE_LINE && -f $GYMCTL_PROPOSAL ]] || return
    IFS= read -r line < "$GYMCTL_PROPOSAL" || return
    command rm -f -- "$GYMCTL_PROPOSAL" || return
    READLINE_LINE=$line
    READLINE_POINT=${#line}
}
bind -x '"\e[17~":__gym_suggest'
`
