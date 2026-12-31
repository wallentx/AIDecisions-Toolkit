function __aid_complete
    set -l current (commandline -ct)
    set -l candidates (command AID __complete (commandline -opc) "$current" 2>/dev/null)
    switch "$candidates[1]"
        case :file
            __fish_complete_path "$current"
        case :dir
            __fish_complete_path "$current" | string match -r '.*/\t?$'
        case '*'
            printf '%s\n' $candidates
    end
end

for cmd in @COMMANDS@
    complete -c $cmd -f -a '(__aid_complete)'
end
