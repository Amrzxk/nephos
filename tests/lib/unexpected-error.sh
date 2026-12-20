# Sourced by every tests/*.sh suite right after `set -Eeuo pipefail`.
#
# set -e stops a suite on any failure outside its own fail() calls, and before
# this trap that exit was silent. The ERR trap names the failing command, its
# line and the function call chain on stderr; it does not exit, so the suite's
# EXIT trap still runs its cleanup and evidence retention afterwards. -E
# (errtrace) makes functions, command substitutions and subshells inherit the
# trap, so a failure inside a helper is reported where it happened and again
# at each caller that it stops. Bash skips the trap wherever it skips set -e
# (if/while/until tests, ||, && and !), also inside the functions and
# command substitutions called there, so expected failures stay quiet.
#
# shellcheck shell=bash
unexpected_error_name="$(basename "$0" .sh)"
unexpected_error() {
    local status=$1 pipe=$2 at="line $3" command=$4 frame
    [ "$pipe" = "$status" ] || command+=" (pipeline statuses: $pipe)"
    for ((frame = 1; frame < ${#FUNCNAME[@]} - 1; frame++)); do
        at+=" in ${FUNCNAME[frame]}() called from line ${BASH_LINENO[frame]}"
    done
    echo "$unexpected_error_name: FAIL unexpected error (exit $status) at $at: $command" >&2
}
trap 'unexpected_error "$?" "${PIPESTATUS[*]}" "$LINENO" "$BASH_COMMAND"' ERR
