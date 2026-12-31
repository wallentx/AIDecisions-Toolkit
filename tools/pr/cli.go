package pr

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"aid/internal/buildinfo"
	"aid/internal/clilimits"
	"aid/internal/config"
	"aid/internal/github"
	"aid/internal/terminal"

	"golang.org/x/term"
)

var cliLimits = clilimits.Table{
	"timeout":            {Min: 0, Max: 3600, OpenMin: true},
	"page-size":          {Min: 1, Max: 100},
	"max-pages":          {Min: 1, Max: 1000},
	"max-items":          {Min: 1, Max: 100000},
	"max-comments":       {Min: 1, Max: 100000},
	"max-requests":       {Min: 2, Max: 10000},
	"max-retained-bytes": {Min: 4096, Max: 67108864},
	"max-response-bytes": {Min: 4096, Max: 33554432},
	"max-output-bytes":   {Min: 4096, Max: 16777216},
	"text-limit":         {Min: 0, Max: 1048576},
}

//go:embed tool.json
var ManifestJSON []byte

//go:embed SKILL.md
var Skill []byte

type settings struct {
	GH               string `yaml:"gh"`
	Hostname         string `yaml:"hostname"`
	PageSize         int    `yaml:"page_size"`
	MaxPages         int    `yaml:"max_pages"`
	MaxItems         int    `yaml:"max_items"`
	MaxComments      int    `yaml:"max_comments"`
	MaxRequests      int    `yaml:"max_requests"`
	MaxRetainedBytes int    `yaml:"max_retained_bytes"`
	MaxResponseBytes int64  `yaml:"max_response_bytes"`
	MaxOutputBytes   int    `yaml:"max_output_bytes"`
	TextLimit        int    `yaml:"text_limit"`
}

func defaults() settings {
	collection := DefaultOptions()
	return settings{GH: "gh", Hostname: "github.com", PageSize: collection.PerPage, MaxPages: collection.MaxPages,
		MaxItems: collection.MaxItems, MaxComments: collection.MaxTotalComments, MaxRequests: collection.MaxRequests,
		MaxRetainedBytes: collection.MaxRetainedBytes, MaxResponseBytes: 8 << 20,
		MaxOutputBytes: 1 << 20, TextLimit: 8000}
}

func Run(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	return run(args, stdout, stderr, func(client github.Client) API { return &client })
}

func run(args []string, stdout, stderr io.Writer, newAPI func(github.Client) API) int {
	initial := defaults()
	flags := flag.NewFlagSet("AID.pr", flag.ContinueOnError)
	flags.SetOutput(stderr)
	repo := flags.String("repo", "", "GitHub repository OWNER/REPO")
	number := flags.Int("pr", 0, "pull request number (with --repo)")
	host := flags.String("hostname", initial.Hostname, "GitHub host; PR URL must match this host")
	gh := flags.String("gh", initial.GH, "GitHub CLI executable")
	configPath := flags.String("config", "", "AID YAML configuration path")
	timeout := flags.Float64("timeout", 120, "total timeout in seconds for collection and optional assessment")
	pageSize := flags.Int("page-size", initial.PageSize, "items requested per API page")
	maxPages := flags.Int("max-pages", initial.MaxPages, "maximum pages per collection")
	maxItems := flags.Int("max-items", initial.MaxItems, "maximum items per collection")
	maxComments := flags.Int("max-comments", initial.MaxComments, "maximum review-thread comments in total")
	maxRequests := flags.Int("max-requests", initial.MaxRequests, "maximum GitHub API requests including final identity read")
	maxRetained := flags.Int("max-retained-bytes", initial.MaxRetainedBytes, "maximum normalized evidence retained during collection")
	maxResponse := flags.Int64("max-response-bytes", initial.MaxResponseBytes, "maximum bytes per GitHub response")
	maxOutput := flags.Int("max-output-bytes", initial.MaxOutputBytes, "maximum encoded JSON result bytes")
	textLimit := flags.Int("text-limit", initial.TextLimit, "maximum characters per body in reports and model input; 0 omits text")
	assess := flags.Bool("assess", false, "assess who should act next on the pull request")
	verbose := flags.Bool("verbose", false, "show review excerpts and classifications with --assess (implies --text)")
	findings := flags.Bool("findings", false, "show unresolved threads and review decisions without a model")
	hasFindings := flags.Bool("has-findings", false, "answer yes, no or unknown about outstanding review feedback")
	provider := flags.String("provider", "", "Decisions provider override for --assess")
	model := flags.String("model", "", "Decisions model override for --assess")
	dryRun := flags.Bool("dry-run", false, "preview locally without running gh, loading credentials, or contacting a model")
	showVersion := flags.Bool("version", false, "print tool and suite versions")
	jsonOutput := flags.Bool("json", false, "emit JSON evidence")
	textOutput := flags.Bool("text", false, "emit a readable status summary")
	cliLimits.Help(flags)
	flags.Usage = func() {
		terminal.Help(stderr, `Usage: AID.pr [options] https://github.com/OWNER/REPO/pull/NUMBER
       AID.pr --repo OWNER/REPO --pr NUMBER [options]

AID.pr uses gh for read-only GitHub requests. By default it makes no model calls.
Use --findings --text before approval to inspect open threads and their links.
Use --has-findings for a short answer. Add --assess to check review prose when needed.
Use --assess --verbose to see the feedback behind each action.
With --assess, it may also check the author's repository permission. For open PRs
with review activity, it sends review metadata and excerpts from reviews,
comments, and replies to the selected provider in at most one request.
The --text-limit 0 option disables model requests.
You can select a provider and model with AID -c or --provider and --model.

Exit 0: complete evidence or a definite Yes or No from --has-findings.
Exit 3: incomplete, capped or changed evidence, or an Unknown answer.
Exit 2: usage error. Exit 1: fatal error.
`)
		terminal.PrintDefaults(flags)
	}
	if err := flags.Parse(interspersedFlags(flags, args)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() > 1 || (*jsonOutput && *textOutput) {
		return cliError(stderr, 2, "use one PR reference and only one output format")
	}
	var metadata struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(ManifestJSON, &metadata); err != nil || metadata.Version == "" {
		return cliError(stderr, 1, "invalid embedded pr manifest")
	}
	if *showVersion {
		if err := json.NewEncoder(stdout).Encode(buildinfo.Info{Command: "AID.pr", ToolVersion: metadata.Version, ReleaseVersion: buildinfo.Version}); err != nil {
			return cliError(stderr, 1, "cannot write version result")
		}
		return 0
	}
	visited := make(map[string]bool)
	flags.Visit(func(f *flag.Flag) { visited[f.Name] = true })
	if !*assess && (visited["provider"] || visited["model"]) {
		return cliError(stderr, 2, "--provider and --model require --assess")
	}
	if *findings && (*assess || *hasFindings) {
		return cliError(stderr, 2, "--findings cannot be combined with --assess or --has-findings")
	}
	if *verbose && (!*assess || *hasFindings || *jsonOutput) {
		return cliError(stderr, 2, "--verbose requires --assess and cannot be combined with --has-findings or --json")
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return cliError(stderr, 2, "cannot load AID configuration")
	}
	var common config.Options
	if *assess {
		var overrides config.Overrides
		if visited["provider"] {
			overrides.Provider = provider
		}
		if visited["model"] {
			overrides.Model = model
		}
		common, err = cfg.ResolveDecisions("pr", overrides)
		if err != nil {
			return cliError(stderr, 2, err.Error())
		}
	} else {
		common, err = cfg.Resolve("pr")
		if err != nil {
			return cliError(stderr, 2, "invalid common settings for pr")
		}
	}
	configured := defaults()
	if err := cfg.DecodeTool("pr", &configured); err != nil {
		return cliError(stderr, 2, "invalid tools.pr settings")
	}
	if !visited["hostname"] {
		*host = configured.Hostname
	}
	if !visited["gh"] {
		*gh = configured.GH
	}
	if !visited["timeout"] {
		*timeout = common.TimeoutSeconds
	}
	for name, pair := range map[string]struct {
		dst   *int
		value int
	}{
		"page-size": {pageSize, configured.PageSize}, "max-pages": {maxPages, configured.MaxPages},
		"max-items": {maxItems, configured.MaxItems}, "max-comments": {maxComments, configured.MaxComments},
		"max-requests": {maxRequests, configured.MaxRequests}, "max-retained-bytes": {maxRetained, configured.MaxRetainedBytes},
		"max-output-bytes": {maxOutput, configured.MaxOutputBytes}, "text-limit": {textLimit, configured.TextLimit},
	} {
		if !visited[name] {
			*pair.dst = pair.value
		}
	}
	if !visited["max-response-bytes"] {
		*maxResponse = configured.MaxResponseBytes
	}
	if *gh == "" {
		return cliError(stderr, 2, "--gh must be set")
	}
	if err := cliLimits.Validate(flags); err != nil {
		return cliError(stderr, 2, err.Error())
	}
	var raw string
	if flags.NArg() == 1 {
		raw = flags.Arg(0)
	}
	ref, err := github.ParsePullRequest(raw, *repo, *number, *host)
	if err != nil {
		return cliError(stderr, 2, "use a valid HTTPS PR URL matching --hostname, or --repo OWNER/REPO --pr NUMBER")
	}
	opts := Options{Assess: *assess, FindingsOnly: *findings, HasFindings: *hasFindings, PerPage: *pageSize, MaxPages: *maxPages, MaxItems: *maxItems, MaxTotalComments: *maxComments, MaxRequests: *maxRequests, MaxRetainedBytes: *maxRetained}
	if *dryRun {
		preview := struct {
			SchemaVersion int                `json:"schema_version"`
			Mode          string             `json:"mode"`
			Reference     github.PullRequest `json:"reference"`
			ReadOnly      bool               `json:"read_only"`
			Timeout       float64            `json:"timeout_seconds"`
			Limits        map[string]int64   `json:"limits"`
			Assessment    map[string]any     `json:"assessment,omitempty"`
			Scope         string             `json:"scope,omitempty"`
		}{1, "dry-run", ref, true, *timeout, map[string]int64{
			"page_size": int64(*pageSize), "max_pages": int64(*maxPages), "max_items": int64(*maxItems),
			"max_comments": int64(*maxComments), "max_requests": int64(*maxRequests),
			"max_retained_bytes": int64(*maxRetained), "max_response_bytes": *maxResponse,
			"max_output_bytes": int64(*maxOutput), "text_limit": int64(*textLimit),
		}, nil, ""}
		if *findings {
			preview.Scope = "findings"
		}
		if *hasFindings {
			preview.Scope = "has_findings"
		}
		if *assess {
			maxModelRequests := 1
			input := "The provider receives review metadata and excerpts from reviews, comments, and replies."
			if *textLimit == 0 {
				maxModelRequests = 0
				input = "The --text-limit 0 option disables model requests."
			}
			preview.Assessment = map[string]any{
				"provider": common.Provider, "model": common.Model, "max_model_requests": maxModelRequests,
				"input": input,
			}
			if !*hasFindings {
				preview.Assessment["optional_github_lookup"] = SourceAuthorPermission
			}
		}
		if err := json.NewEncoder(stdout).Encode(preview); err != nil {
			return cliError(stderr, 1, "cannot write collection preview")
		}
		return 0
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(*timeout*float64(time.Second)))
	defer cancel()
	api := newAPI(github.Client{Executable: *gh, Host: ref.Host, MaxResponseBytes: *maxResponse})
	snapshot := Collect(ctx, api, ref, opts)
	format := common.Output
	if *jsonOutput {
		format = "json"
	} else if *textOutput || *verbose {
		format = "text"
	} else if format == "auto" {
		format = "json"
		if file, ok := stdout.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
			format = "text"
		}
	}
	if *hasFindings {
		result := checkFindings(ctx, snapshot, common, *assess, *textLimit)
		return result.write(stdout, stderr, format)
	}
	if *assess {
		assessPR(ctx, &snapshot, common, *textLimit)
	}
	encoded, complete, err := render(snapshot, *maxOutput, *textLimit)
	if err != nil {
		return cliError(stderr, 1, "cannot encode evidence within output budget; increase --max-output-bytes")
	}
	if format == "text" {
		err = writeText(stdout, encoded, *verbose)
	} else {
		_, err = stdout.Write(encoded)
	}
	if err != nil {
		return cliError(stderr, 1, "cannot write evidence result")
	}
	if complete {
		return 0
	}
	return 3
}

func cliError(w io.Writer, code int, message string) int {
	fmt.Fprintln(w, terminal.For(w).Error("AID.pr:"), message)
	return code
}

// interspersedFlags supports the usual "URL --json" spelling while preserving
// flag values (including values beginning with a dash) and the -- separator.
func interspersedFlags(flags *flag.FlagSet, args []string) []string {
	var options, positional []string
	for index := 0; index < len(args); index++ {
		argument := args[index]
		if argument == "--" {
			positional = append(positional, args[index+1:]...)
			break
		}
		if !strings.HasPrefix(argument, "-") || argument == "-" {
			positional = append(positional, argument)
			continue
		}
		options = append(options, argument)
		name, _, hasValue := strings.Cut(strings.TrimLeft(argument, "-"), "=")
		option := flags.Lookup(name)
		if hasValue || name == "h" || name == "help" {
			continue
		}
		if option == nil {
			continue // flag.Parse will report the unknown option.
		}
		if boolean, ok := option.Value.(interface{ IsBoolFlag() bool }); ok && boolean.IsBoolFlag() {
			continue
		}
		if index+1 < len(args) {
			index++
			options = append(options, args[index])
		} else {
			return options // Preserve flag.Parse's missing-value error.
		}
	}
	return append(append(options, "--"), positional...)
}
