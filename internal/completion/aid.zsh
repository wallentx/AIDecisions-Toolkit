#compdef @COMMANDS@

_aid() {
    local -a candidates
    candidates=("${(@f)$(command AID __complete "${words[1]}" "${(@)words[2,CURRENT-1]}" "$PREFIX" 2>/dev/null)}")
    case $candidates[1] in
        :file|:dir)
            [[ $PREFIX == -*=* ]] && compset -P '*='
            if [[ $candidates[1] == :dir ]]; then
                _files -/
            else
                _files
            fi
            ;;
        ?*) compadd -- "${candidates[@]}" ;;
    esac
}

if [[ $funcstack[1] == _aid || $funcstack[1] == _AID ]]; then
    _aid "$@"
else
    compdef _aid @COMMANDS@
fi
