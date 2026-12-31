package terminal

import (
	"flag"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// Help preserves the original layout, including the final newline.
func Help(w io.Writer, text string) {
	io.WriteString(w, For(w).help(text))
}

var helpToken = regexp.MustCompile(`(?m)^AID - .+|^(Usage|Commands|Examples|Options|Config|Providers|Credentials|Exit [0-9]+):|\bcompletion SHELL\b|\bAID(\.[\w-]+)?\b|\B--?[A-Za-z][\w-]*|\[options\]`)

func (s Style) help(text string) string {
	text = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		return safeRune(r)
	}, text)
	if !s.enabled {
		return text
	}
	return helpToken.ReplaceAllStringFunc(text, func(token string) string {
		switch {
		case strings.HasPrefix(token, "-"), token == "completion SHELL":
			return s.Flag(token)
		case token == "[options]":
			return s.Muted(token)
		case strings.HasSuffix(token, ":"), strings.HasPrefix(token, "AID - "):
			return s.Title(token)
		default:
			return s.Accent(token)
		}
	})
}

// PrintDefaults prints options in name order using the toolkit's long flag
// spelling. The descriptions include any ranges supplied by clilimits.
func PrintDefaults(flags *flag.FlagSet) {
	w := flags.Output()
	s := For(w)
	first := true
	flags.VisitAll(func(f *flag.Flag) {
		if first {
			fmt.Fprintln(w, "\n"+s.Title("Options:"))
			first = false
		}
		name := "--" + f.Name
		if len(f.Name) == 1 {
			name = "-" + f.Name
		}
		argument, usage := flag.UnquoteUsage(f)
		label := s.Flag(name)
		if argument != "" {
			label += " " + s.Muted(argument)
		}
		description := strings.ReplaceAll(s.help(usage), "\n", "\n      ")
		fmt.Fprintf(w, "  %s\n      %s%s\n", label, description, s.Muted(defaultText(f)))
	})
}

// defaultText uses the declared value even if parsing has changed the flag.
func defaultText(f *flag.Flag) string {
	value := f.DefValue
	if value == "" {
		return ""
	}
	if getter, ok := f.Value.(flag.Getter); ok {
		if _, isString := getter.Get().(string); isString {
			value = strconv.Quote(value)
		} else if value == "false" || value == "0" || value == "0s" {
			return ""
		}
	}
	return " (default " + value + ")"
}
