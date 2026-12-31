# Bash splits unquoted '=' and ':' into separate words by default. Rejoin
# them for AID, then return only the part Readline will replace.
_aid() {
    local i word candidate file stem current=${COMP_WORDS[COMP_CWORD]-}
    local -a words=("${COMP_WORDS[0]}")
    local n=0 rest=${COMP_LINE:0:COMP_POINT}
    rest=${rest#*"${COMP_WORDS[0]}"}
    for ((i=1; i<=COMP_CWORD; i++)); do
        word=${COMP_WORDS[i]-}
        # Consume each literal token, including quotes and escaped spaces.
        # A real argument boundary after "foo:" must survive reassembly.
        if (( n )) && [[ $rest != [[:space:]]* && ( $word == [=:] || ${COMP_WORDS[i-1]} == [=:] ) ]]; then
            words[n]+=$word
        else
            words[++n]=$word
        fi
        rest=${rest#*"$word"}
    done
    [[ $current == [=:] ]] && current=
    stem=${words[n]%"$current"}
    COMPREPLY=()
    while IFS= read -r candidate; do
        case $candidate in
            :file|:dir)
                local option=-f prefix=
                [[ $candidate == :dir ]] && option=-d
                if [[ $current == -*=* ]]; then
                    prefix=${current%%=*}=
                    current=${current#*=}
                fi
                current=${current#[\"\']}
                current=${current//\\ / }
                compopt -o filenames 2>/dev/null || :
                while IFS= read -r file; do
                    COMPREPLY+=("$prefix$file")
                done < <(compgen "$option" -- "$current")
                ;;
            *) COMPREPLY+=("${candidate#"$stem"}") ;;
        esac
    done < <(command AID __complete "${words[@]}" 2>/dev/null)
}
complete -F _aid @COMMANDS@
