package launcher

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"aid/internal/config"
	"aid/internal/decisions"
	"aid/internal/terminal"
	"golang.org/x/term"
)

const configHelp = `Usage: AID -c [--config PATH] | AID --config

Choose a Decisions provider and model. Edit the endpoint, key-file path,
suite timeout, and output format. The menu saves only when you enter s.
It uses AID_CONFIG or the XDG config file by default. Enter q to cancel.
`

func configure(path string, args []string, stdin *os.File, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		terminal.Help(stdout, configHelp)
		return 0
	}
	if len(args) != 0 {
		terminal.Help(stderr, configHelp)
		return 2
	}
	if stdin == nil || !term.IsTerminal(int(stdin.Fd())) {
		return fail(stderr, errors.New("AID -c requires a terminal. Run AID -c --help for usage."))
	}
	editor, err := config.OpenEditor(path)
	if err != nil {
		return fail(stderr, err)
	}
	menu := configMenu{style: terminal.For(stderr), in: bufio.NewScanner(stdin), out: stderr, editor: editor}
	err = menu.run()
	if errors.Is(err, errCancelled) {
		fmt.Fprintln(stdout, "Configuration cancelled.")
		return 0
	}
	if err != nil {
		return fail(stderr, err)
	}
	fmt.Fprintf(stdout, "Saved %s / %q in %q.\n", menu.opts.Provider, menu.opts.Model, editor.Config.Path)
	if path == "" {
		fmt.Fprintln(stdout, "Run AID.diff --example --dry-run to preview the request.")
	} else {
		fmt.Fprintln(stdout, "Use the same --config PATH with AID.diff --example --dry-run.")
	}
	return 0
}

type configMenu struct {
	style          terminal.Style
	in             *bufio.Scanner
	out            io.Writer
	editor         *config.Editor
	opts           config.Options
	followDefaults bool
}

var errCancelled = errors.New("configuration cancelled")

func (m *configMenu) ask(prompt string) (string, error) {
	for {
		if _, err := fmt.Fprint(m.out, prompt+m.style.Flag(" > ")); err != nil {
			return "", err
		}
		if !m.in.Scan() {
			if err := m.in.Err(); err != nil {
				return "", err
			}
			return "", errCancelled
		}
		answer := strings.TrimSpace(m.in.Text())
		if strings.EqualFold(answer, "q") {
			return "", errCancelled
		}
		if strings.IndexFunc(answer, unicode.IsControl) < 0 {
			return answer, nil
		}
		fmt.Fprintln(m.out, "Please enter printable characters.")
	}
}

func (m *configMenu) chooseProvider() error {
	providers := decisions.Providers()
	fmt.Fprintln(m.out, "\n"+m.style.Title("    Provider       Decisions API"))
	for i, p := range providers {
		mark := " "
		if string(p.ID) == m.opts.Provider {
			mark = "*"
		}
		fmt.Fprintf(m.out, "%s  %s  %s\n", m.style.Flag(fmt.Sprintf("%s %2d", mark, i+1)), m.style.Accent(fmt.Sprintf("%-12s", p.ID)), p.DisplayName)
	}
	prompt := "Provider number or ID"
	if m.opts.Provider != "" {
		prompt += " [" + m.opts.Provider + "]"
	}
	for {
		id, err := m.ask(prompt)
		if err != nil {
			return err
		}
		if n, err := strconv.Atoi(id); err == nil && n > 0 && n <= len(providers) {
			id = string(providers[n-1].ID)
		}
		if m.opts.Provider != "" && (id == "" || id == m.opts.Provider) {
			break
		}
		if _, ok := decisions.LookupProvider(decisions.Provider(id)); !ok {
			fmt.Fprintln(m.out, "Please select a listed provider.")
			continue
		}
		next, err := m.editor.Defaults(id)
		if err != nil {
			return err
		}
		next.TimeoutSeconds, next.Output = m.opts.TimeoutSeconds, m.opts.Output
		m.opts = next
		break
	}
	return m.chooseModel()
}

func (m *configMenu) chooseModel() error {
	choices := decisions.ModelPresets(decisions.Provider(m.opts.Provider))
	fmt.Fprintln(m.out, "\n"+m.style.Title("Models for "+m.opts.Provider))
	for i, id := range choices {
		fmt.Fprintf(m.out, "  %s  %s\n", m.style.Flag(fmt.Sprintf("%2d", i+1)), id)
	}
	for {
		prompt := "Model ID"
		if len(choices) > 0 {
			prompt = "Model number or custom ID"
		}
		if m.opts.Model != "" {
			prompt += fmt.Sprintf(" [%q]", m.opts.Model)
		}
		id, err := m.ask(prompt)
		if err != nil {
			return err
		}
		if id == "" && m.opts.Model != "" {
			return nil
		}
		if n, err := strconv.Atoi(id); err == nil && len(choices) > 0 {
			if n < 1 || n > len(choices) {
				fmt.Fprintln(m.out, "Please select a listed number or enter a model ID.")
				continue
			}
			id = choices[n-1]
		}
		if id != "" {
			m.opts.Model = id
			return nil
		}
		fmt.Fprintln(m.out, "This provider requires a model ID.")
	}
}

func (m *configMenu) showSettings(info decisions.ProviderInfo) error {
	fmt.Fprintln(m.out, "\n"+m.style.Title("Decisions settings"))
	fmt.Fprintf(m.out, "  [p] Provider       %s\n  [m] Model          %q\n", info.ID, m.opts.Model)
	keyPath := "(none)"
	if m.opts.APIKeyFile != "" {
		resolved, err := m.editor.KeyPath(m.opts.APIKeyFile)
		if err != nil {
			return err
		}
		keyPath = strconv.Quote(resolved)
	}
	endpoint := "(required)"
	if m.opts.Endpoint != "" {
		endpoint = strconv.Quote(m.opts.Endpoint)
	}
	fmt.Fprintf(m.out, "  [e] Endpoint       %s\n  [k] API key file   %s\n", endpoint, keyPath)
	envState := "unset"
	if strings.TrimSpace(os.Getenv(info.APIKeyEnv)) != "" {
		envState = "set, takes precedence"
	}
	fmt.Fprintf(m.out, "      %-14s %s (%s)\n", "Environment", info.APIKeyEnv, envState)
	fmt.Fprintf(m.out, "  [t] Suite timeout  %g seconds\n  [o] Suite output   %s\n", m.opts.TimeoutSeconds, m.opts.Output)
	if m.editor.HasDiffOverrides() {
		if m.followDefaults {
			fmt.Fprintln(m.out, "  [d] AID.diff will drop its provider, model, endpoint and key-file overrides.")
		} else {
			fmt.Fprintln(m.out, "  [d] AID.diff will keep its own overrides. Press d to use the suite settings.")
		}
	}
	if m.editor.HasPROverrides() {
		fmt.Fprintln(m.out, "      AID.pr --assess will keep its tools.pr overrides.")
	}
	_, err := fmt.Fprintln(m.out, "\n  "+m.style.Success("[s] Save settings")+"    "+m.style.Muted("[q] Cancel"))
	return err
}

func (m *configMenu) run() error {
	current, err := decisions.ParseProvider(m.editor.Config.Global.Provider)
	if err != nil {
		return err
	}
	m.opts, err = m.editor.Defaults(string(current))
	if err != nil {
		return err
	}
	fmt.Fprintf(m.out, "%s     %q\n", m.style.Title("AID / Decisions"), m.editor.Config.Path)
	if current == "" || m.opts.Model == "" {
		fmt.Fprintln(m.out, "Select a Decisions provider and model. Enter q at any prompt to cancel.")
	} else {
		fmt.Fprintf(m.out, "Current selection: %s / %q. Enter q at any prompt to cancel.\n", current, m.opts.Model)
	}
	if err := m.chooseProvider(); err != nil {
		return err
	}
	for {
		info, _ := decisions.LookupProvider(decisions.Provider(m.opts.Provider))
		if err := m.showSettings(info); err != nil {
			return err
		}
		action, err := m.ask("Choose a setting or save")
		if err != nil {
			return err
		}
		switch strings.ToLower(action) {
		case "s":
			if m.opts.Endpoint == "" {
				fmt.Fprintln(m.out, "This provider needs an endpoint. Press e to set it.")
				continue
			}
			return m.editor.Save(m.opts, m.followDefaults)
		case "p":
			err = m.chooseProvider()
		case "m":
			err = m.chooseModel()
		case "d":
			if m.editor.HasDiffOverrides() {
				m.followDefaults = !m.followDefaults
			}
		case "e", "k", "t", "o":
			err = m.editField(strings.ToLower(action), info)
		default:
			fmt.Fprintln(m.out, "Choose one of the letters in brackets.")
		}
		if err != nil {
			return err
		}
	}
}

func (m *configMenu) editField(action string, info decisions.ProviderInfo) error {
	prompt := map[string]string{
		"e": "Endpoint URL (- resets to the provider default)",
		"k": "Key file path only (relative to the config directory, - clears it)",
		"t": "Timeout in seconds (greater than 0, at most 3600)",
		"o": "Output (auto, json or text)",
	}
	value, err := m.ask(prompt[action])
	if err != nil || value == "" {
		return err
	}
	switch action {
	case "e":
		if value == "-" {
			value = info.DefaultEndpoint
		}
		if _, err := decisions.ValidateEndpoint(value); err != nil {
			fmt.Fprintln(m.out, err)
			return nil
		}
		m.opts.Endpoint = value
	case "k":
		if value == "-" {
			m.opts.APIKeyFile = ""
		} else if filepath.Base(value) == value {
			fmt.Fprintln(m.out, "Use a path such as ./key or ~/keys/provider. Keep the key itself in the file.")
		} else {
			m.opts.APIKeyFile = value
		}
	case "t":
		seconds, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(seconds) || seconds <= 0 || seconds > 3600 {
			fmt.Fprintln(m.out, "The timeout must be greater than 0 and at most 3600 seconds.")
			return nil
		}
		m.opts.TimeoutSeconds = seconds
	case "o":
		switch value {
		case "auto", "json", "text":
			m.opts.Output = value
		default:
			fmt.Fprintln(m.out, "Choose auto, json or text.")
		}
	}
	return nil
}
