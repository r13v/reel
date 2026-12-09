package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/r13v/reel/internal/config"
	"github.com/r13v/reel/internal/scene"
)

const configUsage = `usage:
  reel config set <gemini|openai|elevenlabs> [--model <id>] [--base-url <url>]
  reel config unset <gemini|openai|elevenlabs>
  reel config theme [--accent #RRGGBB] [--background #RRGGBB] [--text #RRGGBB] [--reset]
  reel config path`

type configIO struct {
	stdin        io.Reader
	stdout       io.Writer
	stderr       io.Writer
	isTTY        func() bool
	readPassword func() ([]byte, error)
}

func defaultConfigIO(stdout io.Writer) configIO {
	return configIO{
		stdin:  os.Stdin,
		stdout: stdout,
		stderr: os.Stderr,
		isTTY: func() bool {
			return term.IsTerminal(int(os.Stdin.Fd()))
		},
		readPassword: func() ([]byte, error) {
			return term.ReadPassword(int(os.Stdin.Fd()))
		},
	}
}

func runConfig(args []string, cio configIO) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		_, err := fmt.Fprintln(cio.stdout, configUsage)
		return err
	}

	switch args[0] {
	case "path":
		if len(args) != 1 {
			return errors.New("usage: reel config path")
		}
		p, err := config.DefaultPath()
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cio.stdout, p)
		return err
	case "set":
		return runConfigSet(args[1:], cio)
	case "unset":
		return runConfigUnset(args[1:], cio)
	case "theme":
		return runConfigTheme(args[1:], cio)
	default:
		return fmt.Errorf("unknown config subcommand %q\n%s", args[0], configUsage)
	}
}

type themeFlags struct {
	accent, bg, text string
	setAccent        bool
	setBG            bool
	setText          bool
	reset            bool
	setReset         bool
}

func parseConfigThemeFlags(args []string) (themeFlags, error) {
	fs := flag.NewFlagSet("config theme", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	accentFlag := fs.String("accent", "", "accent color (#RRGGBB)")
	bgFlag := fs.String("background", "", "background color (#RRGGBB)")
	textFlag := fs.String("text", "", "text color (#RRGGBB)")
	resetFlag := fs.Bool("reset", false, "reset theme to defaults")

	if err := fs.Parse(args); err != nil {
		return themeFlags{}, err
	}
	if fs.NArg() != 0 {
		return themeFlags{}, errors.New("usage: reel config theme [--accent #RRGGBB] [--background #RRGGBB] [--text #RRGGBB] [--reset]")
	}

	tf := themeFlags{
		accent: strings.TrimSpace(*accentFlag),
		bg:     strings.TrimSpace(*bgFlag),
		text:   strings.TrimSpace(*textFlag),
		reset:  *resetFlag,
	}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "accent":
			tf.setAccent = true
		case "background":
			tf.setBG = true
		case "text":
			tf.setText = true
		case "reset":
			tf.setReset = true
		}
	})
	if tf.setReset && (tf.setAccent || tf.setBG || tf.setText) {
		return themeFlags{}, errors.New("--reset cannot be combined with --accent, --background, or --text")
	}
	return tf, nil
}

func runConfigTheme(args []string, cio configIO) error {
	tf, err := parseConfigThemeFlags(args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err = fmt.Fprintln(cio.stdout, configUsage)
			return err
		}
		return err
	}

	cfgPath, err := config.DefaultPath()
	if err != nil {
		return err
	}
	cfg, _, err := config.Load(cfgPath)
	if err != nil {
		return err
	}

	if !tf.setReset && !tf.setAccent && !tf.setBG && !tf.setText {
		_, err = fmt.Fprintf(cio.stdout, "theme: %s\nusage: reel config theme [--accent #RRGGBB] [--background #RRGGBB] [--text #RRGGBB] [--reset]\n", formatThemeSummary(cfg.Theme))
		return err
	}
	if tf.setReset && tf.reset {
		cfg.Theme = scene.Theme{}
		if err := config.Save(cfgPath, cfg); err != nil {
			return err
		}
		_, err = fmt.Fprintf(cio.stdout, "reset theme to default in %s\n", cfgPath)
		return err
	}

	if tf.setAccent {
		cfg.Theme.Accent = tf.accent
	}
	if tf.setBG {
		cfg.Theme.Background = tf.bg
	}
	if tf.setText {
		cfg.Theme.Text = tf.text
	}
	if err := config.Save(cfgPath, cfg); err != nil {
		return err
	}
	resolved := scene.DefaultTheme().Merge(cfg.Theme)
	_, err = fmt.Fprintf(cio.stdout, "updated theme in %s (accent=%s, background=%s, text=%s)\n", cfgPath, resolved.Accent, resolved.Background, resolved.Text)
	return err
}

func formatThemeSummary(custom scene.Theme) string {
	resolved := scene.DefaultTheme().Merge(custom.Trimmed())
	kind := "default"
	if !custom.Trimmed().IsZero() {
		kind = "custom"
	}
	return fmt.Sprintf("%s (accent=%s, background=%s, text=%s)", kind, resolved.Accent, resolved.Background, resolved.Text)
}

func runConfigUnset(args []string, cio configIO) error {
	if len(args) != 1 {
		return errors.New("usage: reel config unset <gemini|openai|elevenlabs>")
	}
	provider := args[0]
	if !config.IsValidProvider(provider) {
		return fmt.Errorf("unknown provider %q (expected gemini, openai, or elevenlabs)", provider)
	}

	cfgPath, err := config.DefaultPath()
	if err != nil {
		return err
	}
	cfg, _, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	if _, ok := cfg.Providers[provider]; !ok {
		_, err = fmt.Fprintf(cio.stdout, "%s is not configured in %s\n", provider, cfgPath)
		return err
	}
	delete(cfg.Providers, provider)
	if err := config.Save(cfgPath, cfg); err != nil {
		return err
	}
	_, err = fmt.Fprintf(cio.stdout, "removed %s from %s\n", provider, cfgPath)
	return err
}

func parseConfigSetArgs(args []string) (provider, model, baseURL string, setModel, setBaseURL bool, err error) {
	if len(args) == 0 {
		return "", "", "", false, false, errors.New("usage: reel config set <gemini|openai|elevenlabs> [--model <id>] [--base-url <url>]")
	}

	fs := flag.NewFlagSet("config set", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	modelFlag := fs.String("model", "", "default model ID")
	baseURLFlag := fs.String("base-url", "", "custom OpenAI-compatible base URL")

	var parseArgs []string
	if !strings.HasPrefix(args[0], "-") {
		provider = args[0]
		parseArgs = args[1:]
	} else {
		parseArgs = args
	}

	if err := fs.Parse(parseArgs); err != nil {
		return "", "", "", false, false, err
	}
	if provider == "" {
		if fs.NArg() != 1 {
			return "", "", "", false, false, errors.New("usage: reel config set <gemini|openai|elevenlabs> [--model <id>] [--base-url <url>]")
		}
		provider = fs.Arg(0)
	} else if fs.NArg() != 0 {
		return "", "", "", false, false, errors.New("usage: reel config set <gemini|openai|elevenlabs> [--model <id>] [--base-url <url>]")
	}

	if !config.IsValidProvider(provider) {
		return "", "", "", false, false, fmt.Errorf("unknown provider %q (expected gemini, openai, or elevenlabs)", provider)
	}

	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "model":
			setModel = true
		case "base-url":
			setBaseURL = true
		}
	})
	if setBaseURL && provider != "openai" {
		return "", "", "", false, false, errors.New("--base-url is only supported for openai")
	}
	return provider, strings.TrimSpace(*modelFlag), strings.TrimSpace(*baseURLFlag), setModel, setBaseURL, nil
}

func runConfigSet(args []string, cio configIO) error {
	provider, modelVal, baseURLVal, setModel, setBaseURL, err := parseConfigSetArgs(args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err = fmt.Fprintln(cio.stdout, configUsage)
			return err
		}
		return err
	}

	cfgPath, err := config.DefaultPath()
	if err != nil {
		return err
	}
	cfg, _, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	if cfg.Providers == nil {
		cfg.Providers = make(map[string]config.ProviderConfig)
	}
	entry := cfg.Providers[provider]

	if setModel || setBaseURL {
		if setModel {
			entry.Model = modelVal
		}
		if setBaseURL {
			entry.BaseURL = baseURLVal
		}
		cfg.Providers[provider] = entry
		if err := config.Save(cfgPath, cfg); err != nil {
			return err
		}
		_, err = fmt.Fprintf(cio.stdout, "updated %s in %s (0600)\n", provider, cfgPath)
		return err
	}

	if !cio.isTTY() {
		return fmt.Errorf("interactive setup requires a terminal; run 'reel config set %s' in your own interactive terminal (never paste API keys into chat)", provider)
	}

	updated, err := promptProviderConfig(provider, entry, cio)
	if err != nil {
		return err
	}
	cfg.Providers[provider] = updated
	if err := config.Save(cfgPath, cfg); err != nil {
		return err
	}
	_, err = fmt.Fprintf(cio.stdout, "saved %s in %s (0600)\n", provider, cfgPath)
	return err
}

func promptProviderConfig(provider string, existing config.ProviderConfig, cio configIO) (config.ProviderConfig, error) {
	keyPrompt := fmt.Sprintf("%s API key", provider)
	if provider == "openai" {
		keyPrompt += " (leave empty for local server with base URL)"
	}
	if existing.APIKey != "" {
		keyPrompt += " [Enter to keep existing]"
	}
	if _, err := fmt.Fprintf(cio.stderr, "%s: ", keyPrompt); err != nil {
		return config.ProviderConfig{}, err
	}
	rawKey, err := cio.readPassword()
	_, _ = fmt.Fprintln(cio.stderr)
	if err != nil {
		return config.ProviderConfig{}, fmt.Errorf("read API key: %w", err)
	}
	if key := strings.TrimSpace(string(rawKey)); key != "" {
		existing.APIKey = key
	}

	reader := bufio.NewReader(cio.stdin)
	modelPrompt := fmt.Sprintf("%s default model (e.g. %s)", provider, exampleModel(provider))
	if existing.Model != "" {
		modelPrompt += fmt.Sprintf(" [Enter to keep %s]", existing.Model)
	} else {
		modelPrompt += " [Enter to skip]"
	}
	modelIn, err := promptLine(reader, cio.stderr, modelPrompt+": ")
	if err != nil {
		return config.ProviderConfig{}, err
	}
	if modelIn != "" {
		existing.Model = modelIn
	}

	if provider == "openai" {
		basePrompt := "openai base URL (optional, e.g. http://127.0.0.1:8880/v1)"
		if existing.BaseURL != "" {
			basePrompt += fmt.Sprintf(" [Enter to keep %s]", existing.BaseURL)
		} else {
			basePrompt += " [Enter to skip]"
		}
		baseIn, err := promptLine(reader, cio.stderr, basePrompt+": ")
		if err != nil {
			return config.ProviderConfig{}, err
		}
		if baseIn != "" {
			existing.BaseURL = baseIn
		}
	}

	if provider == "openai" {
		if existing.APIKey == "" && existing.BaseURL == "" {
			return config.ProviderConfig{}, errors.New("openai requires either an API key or a base URL")
		}
	} else if existing.APIKey == "" {
		return config.ProviderConfig{}, fmt.Errorf("%s API key must not be empty", provider)
	}
	return existing, nil
}

func promptLine(r *bufio.Reader, w io.Writer, prompt string) (string, error) {
	if _, err := fmt.Fprint(w, prompt); err != nil {
		return "", err
	}
	line, err := r.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func exampleModel(provider string) string {
	switch provider {
	case "gemini":
		return "gemini-3.8-flash-tts"
	case "openai":
		return "gpt-4o-mini-tts"
	case "elevenlabs":
		return "eleven_multilingual_v2"
	default:
		return ""
	}
}
