function __aid_complete
    set -l current (commandline -ct)
    set -l candidates (command AID __complete (commandline -opc) "$current" 2>/dev/null)
    switch "$candidates[1]"
        case :file :dir
            set -l prefix ''
            if string match -q -- '-*=*' "$current"
                set -l parts (string split -m 1 -- = "$current")
                set prefix "$parts[1]="
                set current "$parts[2]"
            end
            set -l target (string unescape -- "$current")
            for entry in (__fish_complete_path "$target")
                if test "$candidates[1]" = :dir
                    string match -qr -- '/(\t.*)?$' "$entry"; or continue
                end
                printf '%s%s\n' "$prefix" "$entry"
            end
        case '*'
            printf '%s\n' $candidates
    end
end

for cmd in @COMMANDS@
    complete -c $cmd -f -a '(__aid_complete)'
end
