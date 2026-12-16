package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"aid/internal/bounded"
	"aid/internal/decisions"
	"go.yaml.in/yaml/v3"
)

// Editor holds the config as it was when the menu opened. A missing file
// starts with the bundled settings in memory until the user saves.
type Editor struct {
	Config   Config
	original []byte
	diff     toolOptionsLayer
	pr       toolOptionsLayer
}

func readEditable(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("the config editor requires a regular file")
	}
	return bounded.File(path, 1<<20, "AID config")
}

func OpenEditor(path string) (*Editor, error) {
	path, err := configPath(path)
	if err != nil {
		return nil, err
	}
	data, err := readEditable(path)
	if err != nil {
		return nil, err
	}
	e := &Editor{original: data}
	if data == nil {
		data = DefaultYAML
	}
	e.Config, err = decode(path, data)
	if err != nil {
		return nil, fmt.Errorf("cannot edit %q: %w", path, err)
	}
	if err := e.Config.DecodeTool("diff", &e.diff); err != nil {
		return nil, err
	}
	if err := e.Config.DecodeTool("pr", &e.pr); err != nil {
		return nil, err
	}
	return e, nil
}

// Defaults uses the same precedence as the CLI, excluding tool overrides.
func (e *Editor) Defaults(provider string) (Options, error) {
	cfg := e.Config
	cfg.Tools = nil
	if provider == "" {
		return Options{TimeoutSeconds: cfg.Global.TimeoutSeconds, Output: cfg.Global.Output}, nil
	}
	return cfg.resolveDecisions("diff", Overrides{Provider: &provider})
}

// KeyPath resolves a menu entry relative to the same file used by the CLI.
func (e *Editor) KeyPath(path string) (string, error) {
	return resolveConfigPath(filepath.Dir(e.Config.Path), path)
}

func (e *Editor) HasDiffOverrides() bool {
	d := e.diff
	return d.Provider != nil || d.Model != nil || d.Endpoint != nil || d.APIKeyFile != nil || len(d.APIKeyFiles) != 0
}

func (e *Editor) HasPROverrides() bool {
	p := e.pr
	return p.Provider != nil || p.Model != nil || p.Endpoint != nil || p.APIKeyFile != nil || len(p.APIKeyFiles) != 0
}

func (layer toolOptionsLayer) inheritsProviderSettings() bool {
	return layer.Provider == nil && (layer.Model != nil || layer.Endpoint != nil || layer.APIKeyFile != nil)
}

// yamlField finds or adds a mapping entry without decoding unrelated tools
// into generic Go values. YAML permits empty sections such as "providers:".
func yamlField(parent *yaml.Node, name string) *yaml.Node {
	if parent.ShortTag() == "!!null" {
		parent.Kind, parent.Tag, parent.Value = yaml.MappingNode, "!!map", ""
	}
	for i := 0; i < len(parent.Content); i += 2 {
		if parent.Content[i].Value == name {
			return parent.Content[i+1]
		}
	}
	key := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name}
	value := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	parent.Content = append(parent.Content, key, value)
	return value
}

func editableTree(node *yaml.Node) bool {
	if node.Kind == yaml.AliasNode || node.Anchor != "" || node.ShortTag() == "!!merge" {
		return false
	}
	for _, child := range node.Content {
		if !editableTree(child) {
			return false
		}
	}
	return true
}

func setValue(node *yaml.Node, key string, value any) {
	field := yamlField(node, key)
	// Only strings and finite timeouts are written here.
	var scalar yaml.Node
	_ = scalar.Encode(value)
	scalar.HeadComment, scalar.LineComment, scalar.FootComment = field.HeadComment, field.LineComment, field.FootComment
	*field = scalar
}

func removeValues(node *yaml.Node, names ...string) {
	for i := len(node.Content) - 2; i >= 0; i -= 2 {
		for _, name := range names {
			if node.Content[i].Value == name {
				node.Content = append(node.Content[:i], node.Content[i+2:]...)
				break
			}
		}
	}
}

func (e *Editor) Save(opts Options, followDefaults bool) error {
	info, ok := decisions.LookupProvider(decisions.Provider(opts.Provider))
	if !ok {
		return errors.New("choose a registered Decisions provider")
	}
	prior, err := e.Defaults(opts.Provider)
	if err != nil {
		return err
	}
	if err := validate(opts); err != nil {
		return err
	}
	if strings.TrimSpace(opts.Model) == "" || strings.TrimSpace(opts.Endpoint) == "" {
		return errors.New("a model and an endpoint are required")
	}
	if _, err := decisions.ValidateEndpoint(opts.Endpoint); err != nil {
		return err
	}

	data := e.original
	if data == nil {
		data = DefaultYAML
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return err
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode || !editableTree(&doc) {
		return errors.New("the editor requires plain YAML mappings without anchors or merges")
	}
	e.apply(doc.Content[0], info, opts, prior, followDefaults)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	cfg, err := decode(e.Config.Path, buf.Bytes())
	if err != nil {
		return err
	}
	if _, err := cfg.resolveDecisions("diff", Overrides{}); err != nil {
		return err
	}
	return e.write(buf.Bytes())
}

func (e *Editor) apply(root *yaml.Node, info decisions.ProviderInfo, opts, prior Options, followDefaults bool) {
	global := yamlField(root, "global")
	providers := yamlField(root, "providers")
	oldProvider, _ := decisions.ParseProvider(e.Config.Global.Provider)
	// Before the provider setting existed, unscoped model, endpoint and
	// credential fields belonged to OpenAI. Keep them on that profile.
	if oldProvider == "" {
		oldProvider = decisions.ProviderOpenAI
	}
	switched := string(oldProvider) != opts.Provider
	if switched {
		// Legacy model and endpoint defaults belong to the previous provider.
		previous := e.Config.Providers[string(oldProvider)]
		if e.Config.Global.Model != "" && previous.Model == "" {
			setValue(yamlField(providers, string(oldProvider)), "model", e.Config.Global.Model)
		}
		if e.Config.Global.Endpoint != "" && previous.Endpoint == "" {
			setValue(yamlField(providers, string(oldProvider)), "endpoint", e.Config.Global.Endpoint)
		}
		removeValues(global, "model", "endpoint")
	}
	setValue(global, "provider", opts.Provider)
	if opts.Output != e.Config.Global.Output {
		setValue(global, "output", opts.Output)
	}
	if opts.TimeoutSeconds != e.Config.Global.TimeoutSeconds {
		setValue(global, "timeout_seconds", opts.TimeoutSeconds)
	}
	settings := yamlField(providers, opts.Provider)
	setValue(settings, "model", opts.Model)
	if opts.Endpoint != prior.Endpoint {
		if opts.Endpoint == info.DefaultEndpoint {
			removeValues(settings, "endpoint")
			removeValues(global, "endpoint")
		} else {
			setValue(settings, "endpoint", opts.Endpoint)
		}
	}
	if opts.APIKeyFile != prior.APIKeyFile {
		setValue(settings, "api_key_file", opts.APIKeyFile)
		if opts.APIKeyFile == "" {
			if e.Config.Global.APIKeyFiles[opts.Provider] != "" {
				removeValues(yamlField(global, "api_key_files"), opts.Provider)
			}
			if info.ID == decisions.ProviderOpenAI {
				removeValues(global, "api_key_file")
			}
		}
	}
	if e.HasDiffOverrides() {
		diff := yamlField(yamlField(root, "tools"), "diff")
		if followDefaults {
			removeValues(diff, "provider", "model", "endpoint", "api_key_file", "api_key_files")
		} else if switched && e.diff.inheritsProviderSettings() {
			// An inherited provider must not send an existing key to a new host.
			setValue(diff, "provider", string(oldProvider))
		}
	}
	if switched && e.pr.inheritsProviderSettings() {
		setValue(yamlField(yamlField(root, "tools"), "pr"), "provider", string(oldProvider))
	}
}

func (e *Editor) write(data []byte) error {
	path := e.Config.Path
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// Serialize the unchanged check and replacement across AID editors.
	// The lock itself is the staged config, so rename also releases it.
	f, err := os.OpenFile(path+".lock", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("the configuration is locked at %q", path+".lock")
	}
	if err != nil {
		return err
	}
	published := false
	defer func() {
		if !published {
			os.Remove(f.Name())
		}
	}()
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	current, err := readEditable(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, e.original) || (current == nil) != (e.original == nil) {
		return errors.New("the config changed while the menu was open; reopen it to review the new values")
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	published = true
	return nil
}
