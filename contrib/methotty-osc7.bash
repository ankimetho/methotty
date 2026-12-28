# MethoTTY: tell the terminal the current directory (OSC 7) at every prompt.
# Relative paths in command output then open from the right directory,
# even after "cd". Source this file from ~/.bashrc:
#   [ -f /path/to/methotty-osc7.bash ] && . /path/to/methotty-osc7.bash
__methotty_osc7() {
	local p=${PWD//%/%25}
	p=${p//\?/%3F}
	p=${p//#/%23}
	printf '\e]7;file://%s%s\e\\' "$HOSTNAME" "$p"
}
case ";${PROMPT_COMMAND-};" in
*";__methotty_osc7;"*) ;;
*) PROMPT_COMMAND="__methotty_osc7${PROMPT_COMMAND:+;$PROMPT_COMMAND}" ;;
esac
