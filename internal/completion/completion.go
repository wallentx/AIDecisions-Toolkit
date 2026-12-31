// Package completion supplies offline shell completions for the AID suite.
package completion

import (
	"embed"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"aid/internal/decisions"
	"aid/internal/terminal"
)

//go:embed aid.*
var scripts embed.FS

var shells = []string{"bash", "zsh", "fish", "powershell"}

// Run writes a script that registers all suite executables in one shell.
func Run(args []string, stdout, stderr io.Writer) int {
	usage := "Usage: AID completion " + strings.Join(shells, "|") + "\n"
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		terminal.Help(stdout, usage)
		return 0
	}
	if len(args) != 1 || !slices.Contains(shells, args[0]) {
		terminal.Help(stderr, usage)
		return 2
	}
	script, err := scripts.ReadFile("aid." + args[0])
	if err == nil {
		names := slices.Sorted(maps.Keys(commands))
		sep := " "
		if args[0] == "powershell" {
			sep = ","
		}
		_, err = io.WriteString(stdout, strings.ReplaceAll(string(script), "@COMMANDS@", strings.Join(names, sep)))
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}

// An equals sign marks a flag that consumes a value. The CLI help tests check
// the names and argument types without running any collectors at completion time.
const (
	help   = "-h --help "
	common = help + "--config= --timeout= --version --json --dry-run "
	github = common + "--text --gh= --hostname= --max-response-bytes= --max-output-bytes= "
	paged  = github + "--repo= --max-pages= --max-requests= "
)

var commands = map[string]string{
	"AID": help + "-b --build -c --config= -i --init -l --list -u --update -v --version --mcp completion --completion",
	"AID.ci": paged + `--run= --attempt= --page-size= --max-jobs= --max-log-jobs= --max-retained-bytes=
		--max-annotations= --max-artifacts= --max-log-bytes= --max-excerpts= --context-lines=
		--max-excerpt-lines= --max-line-characters= --max-log-lines=`,
	"AID.diff": common + `--diff= --staged --example --checks= --context= --provider= --model=
		--endpoint= --api-key-file= --output=`,
	"AID.discover": common + `--input= --reflect= --provider= --project= --days= --all-projects --criteria=
		--inventory= --cache-dir= --cache-ttl= --refresh --no-cache --snapshot= --evidence= --records
		--offset= --page-size= --min-sessions= --text-offset= --text-limit= --max-output-bytes=`,
	"AID.pr": paged + `--pr= --page-size= --max-items= --max-comments= --max-retained-bytes=
		--text-limit= --assess --verbose --findings --has-findings --provider= --model=`,
	"AID.pr-delta":     paged + "--pr= --reviewer= --since-commit= --max-commit-patches= --max-hunks= --text-limit=",
	"AID.review-queue": github + "--owner= --reviewer= --workspace= --no-delta --max-prs= --delta-concurrency= --title-limit=",
	"AID.runtime":      common + "--file= --host-manifest= --max-file-bytes= --text",
}

func actionFlags(action string) string {
	switch action {
	case "-i", "--init":
		return help + "--config= --provider= --dry-run --list --remove --yes"
	case "-u", "--update":
		return help + "--config= --repo= --install-dir= --check --dry-run"
	case "-l", "--list", "-v", "--version":
		return help + "--config= --json"
	case "-c":
		return help + "--config="
	case "--mcp":
		return "--config="
	case "completion", "--completion":
		return help + strings.Join(shells, " ")
	default:
		return ""
	}
}

// Complete handles __complete COMMAND [WORD ...] CURRENT. The last word may
// be empty. Shells receive one literal candidate per line, or a directive
// to use their native file or directory completion.
func Complete(args []string, stdout io.Writer) int {
	if len(args) < 2 {
		return 2
	}
	cmd := strings.TrimSuffix(filepath.Base(args[0]), ".exe")
	flags := strings.Fields(commands[cmd])
	current := args[len(args)-1]
	var action, pending, provider string
	var imported bool
	for _, word := range args[1 : len(args)-1] {
		if pending != "" {
			if pending == "--provider" {
				provider = word
			}
			pending = ""
			continue
		}
		if word == "--" {
			if cmd == "AID.runtime" {
				fmt.Fprintln(stdout, ":file")
			}
			return 0
		}
		name, value, inline := strings.Cut(word, "=")
		if slices.Contains(flags, name+"=") {
			if name == "--input" || name == "--snapshot" {
				imported = true
			}
			if !inline {
				pending = name
			} else if name == "--provider" {
				provider = value
			}
		} else if cmd == "AID" && action == "" {
			action = word
			flags = strings.Fields(actionFlags(action))
		}
	}

	prefix := ""
	if name, _, inline := strings.Cut(current, "="); inline && pending == "" && slices.Contains(flags, name+"=") {
		pending, prefix = name, name+"="
	}
	if pending != "" {
		flags = values(cmd, pending, strings.Trim(provider, "'\""), imported)
		if cmd == "AID" && pending == "--provider" {
			// A comma continues the installer's client list. Only known IDs
			// can become part of a suggested command line.
			parts := strings.Split(strings.TrimPrefix(current, prefix), ",")
			for _, id := range parts[:len(parts)-1] {
				if !slices.Contains(flags, id) {
					return 0
				}
				prefix += id + ","
			}
		}
	} else if (action == "completion" || action == "--completion") && !strings.HasPrefix(current, "-") {
		flags = shells
	} else if cmd == "AID.runtime" && current != "" && !strings.HasPrefix(current, "-") {
		flags = []string{":file"}
	}
	for _, flag := range flags {
		if flag == ":file" || flag == ":dir" {
			fmt.Fprintln(stdout, flag)
			continue
		}
		candidate := prefix + strings.TrimSuffix(flag, "=")
		if strings.HasPrefix(candidate, current) {
			fmt.Fprintln(stdout, candidate)
		}
	}
	return 0
}

func values(cmd, flag, provider string, imported bool) []string {
	switch flag {
	case "--provider":
		clients := []string{"codex", "claude", "cursor", "gemini", "antigravity", "opencode", "copilot"}
		switch cmd {
		case "AID":
			return clients
		case "AID.discover":
			// Reflect can scan native history for these two clients. AID
			// also accepts other labels in normalized input and snapshots.
			if !imported {
				return []string{"codex", "claude"}
			}
			return append(clients, "all")
		default:
			return decisions.ProviderIDs()
		}
	case "--model":
		if provider != "" {
			return decisions.ModelPresets(decisions.Provider(provider))
		}
		var models []string
		for _, info := range decisions.Providers() {
			models = append(models, decisions.ModelPresets(info.ID)...)
		}
		slices.Sort(models)
		return slices.Compact(models)
	case "--output":
		return []string{"auto", "json", "text", "table"}
	case "--cache-dir", "--project", "--workspace", "--install-dir":
		return []string{":dir"}
	case "--config", "--diff", "--checks", "--api-key-file", "--file", "--host-manifest",
		"--input", "--reflect", "--criteria", "--inventory", "--gh":
		return []string{":file"}
	default:
		return nil
	}
}
