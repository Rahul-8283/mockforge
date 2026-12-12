package main

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Rahul-8283/mockforge/app"
	"github.com/Rahul-8283/mockforge/ca"
	"github.com/Rahul-8283/mockforge/config"
	"github.com/Rahul-8283/mockforge/doctor"
	"github.com/Rahul-8283/mockforge/store"
	"github.com/Rahul-8283/mockforge/synth"
	"github.com/Rahul-8283/mockforge/verify"
	"github.com/spf13/cobra"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

type rootOptions struct {
	cfgPath  string
	mode     string
	port     int
	verbose  bool
	logLevel string
}

func (o *rootOptions) effectiveLogLevel() (string, error) {
	level := o.logLevel
	if o.verbose && level == "info" {
		level = "debug"
	}
	if !slices.Contains([]string{"debug", "info", "warn", "error"}, level) {
		return "", fmt.Errorf("invalid log-level %q (expected debug|info|warn|error)", level)
	}
	return level, nil
}

type childExitError struct {
	code int
}

func (e childExitError) Error() string {
	return fmt.Sprintf("child process exited with status %d", e.code)
}

func main() {
	if err := newRootCmd().Execute(); err != nil {
		var childErr childExitError
		if errors.As(err, &childErr) {
			os.Exit(childErr.code)
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	opts := &rootOptions{}

	root := &cobra.Command{
		Use:   "mockforge",
		Short: "Local TLS-terminating MITM proxy, record-replay engine & AI API virtualizer",
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			_, err := opts.effectiveLogLevel()
			return err
		},
	}

	pf := root.PersistentFlags()
	pf.StringVarP(&opts.cfgPath, "config", "c", "mockforge.yaml", "path to mockforge.yaml")
	pf.StringVar(&opts.mode, "mode", "", "override mode (auto|record|replay)")
	pf.IntVar(&opts.port, "port", 0, "override proxy listen port without modifying config on disk")
	pf.BoolVarP(&opts.verbose, "verbose", "v", false, "enable verbose proxy trace logs (sets log-level to debug)")
	pf.StringVar(&opts.logLevel, "log-level", "info", "set log level (debug|info|warn|error)")

	root.AddCommand(
		&cobra.Command{
			Use:   "version",
			Short: "Print MockForge version metadata",
			Run: func(cmd *cobra.Command, args []string) {
				fmt.Fprintf(cmd.OutOrStdout(), "mockforge %s (commit %s, built %s)\n", version, commit, date)
			},
		},
		newInitCmd(opts),
		newDoctorCmd(opts),
		newWrapCmd(opts),
		newRecordCmd(opts),
		newReplayCmd(opts),
		newScenarioCmd(opts),
		newVerifyCmd(opts),
	)

	return root
}

func newInitCmd(opts *rootOptions) *cobra.Command {
	var (
		force     bool
		configDir string
	)

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Generate local ECDSA P-256 Root CA and starter config",
		RunE: func(cmd *cobra.Command, args []string) error {
			res, err := ca.EnsureRootCA(ca.EnsureOptions{
				ConfigDir: configDir,
				Force:     force,
			})
			if err != nil {
				return err
			}

			switch {
			case res.Created:
				fmt.Fprintf(cmd.OutOrStdout(), "Created Root CA at %s (SHA-256: %s)\n", res.CA.CertPath, res.CA.FingerprintSHA256)
			case res.Regenerated:
				fmt.Fprintf(cmd.OutOrStdout(), "Regenerated Root CA at %s (SHA-256: %s)\n", res.CA.CertPath, res.CA.FingerprintSHA256)
			default:
				fmt.Fprintf(cmd.OutOrStdout(), "Root CA already exists at %s (SHA-256: %s)\n", res.CA.CertPath, res.CA.FingerprintSHA256)
			}

			if res.BundleRefreshed {
				fmt.Fprintf(cmd.OutOrStdout(), "Generated merged CA bundle at %s (%d system roots)\n", res.CA.BundlePath, res.SystemRootCount)
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "Merged CA bundle up to date at %s (%d system roots)\n", res.CA.BundlePath, res.SystemRootCount)
			}

			created, err := config.WriteStarterIfAbsent(opts.cfgPath)
			if err != nil {
				return err
			}
			if created {
				fmt.Fprintf(cmd.OutOrStdout(), "Created starter config %s\n", opts.cfgPath)
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "Config %s already exists; leaving untouched\n", opts.cfgPath)
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&force, "force", false, "overwrite existing Root CA and merged bundle")
	cmd.Flags().StringVar(&configDir, "config-dir", "", "override directory for Root CA and merged CA bundle")
	return cmd
}

func newWrapCmd(opts *rootOptions) *cobra.Command {
	var (
		noTUI      bool
		fastStream bool
		configDir  string
	)

	cmd := &cobra.Command{
		Use:           "wrap [flags] -- <command> [args...]",
		Short:         "Launch a dev command with scoped TLS proxy & CA environment",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			childArgs, err := extractWrapCommand(cmd, args)
			if err != nil {
				return err
			}
			cfg, found, err := loadAndOverrideConfig(cmd, opts)
			if err != nil {
				return err
			}
			level, err := opts.effectiveLogLevel()
			if err != nil {
				return err
			}

			cfgPath := ""
			if found {
				cfgPath = opts.cfgPath
			}

			sigCtx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			code, runErr := app.RunWrap(sigCtx, app.WrapOptions{
				Config:     cfg,
				ConfigPath: cfgPath,
				ConfigDir:  configDir,
				ChildArgs:  childArgs,
				NoTUI:      noTUI,
				FastStream: fastStream,
				LogLevel:   level,
				Stdin:      cmd.InOrStdin(),
				Stdout:     cmd.OutOrStdout(),
				Stderr:     cmd.ErrOrStderr(),
				LogWriter:  cmd.ErrOrStderr(),
			})
			if runErr != nil {
				if code != 0 {
					var exitErr interface{ ExitCode() int }
					if errors.As(runErr, &exitErr) {
						return childExitError{code: code}
					}
				}
				return runErr
			}
			if code != 0 {
				return childExitError{code: code}
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&noTUI, "no-tui", false, "disable interactive TUI and emit concise console logs")
	cmd.Flags().BoolVar(&fastStream, "fast-stream", false, "skip SSE delta_ms sleeps during replay")
	cmd.Flags().StringVar(&configDir, "config-dir", "", "override directory for Root CA and merged CA bundle")
	return cmd
}

func newRecordCmd(opts *rootOptions) *cobra.Command {
	var (
		allowlist []string
		configDir string
		noTUI     bool
	)

	cmd := &cobra.Command{
		Use:           "record",
		Short:         "Run standalone proxy in explicit record mode",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runStandaloneProxy(
				cmd,
				opts,
				config.ModeRecord,
				configDir,
				noTUI,
				false,
				false,
				allowlist,
				cmd.Flags().Changed("allowlist"),
			)
		},
	}

	cmd.Flags().StringSliceVar(&allowlist, "allowlist", nil, "override allowlisted domains for interception")
	cmd.Flags().StringVar(&configDir, "config-dir", "", "override directory for Root CA and merged CA bundle")
	cmd.Flags().BoolVar(&noTUI, "no-tui", false, "disable interactive TUI and emit concise console logs")
	return cmd
}

func newReplayCmd(opts *rootOptions) *cobra.Command {
	var (
		strict     bool
		fastStream bool
		configDir  string
		noTUI      bool
	)

	cmd := &cobra.Command{
		Use:           "replay",
		Short:         "Run standalone proxy strictly offline in replay mode",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runStandaloneProxy(
				cmd,
				opts,
				config.ModeReplay,
				configDir,
				noTUI,
				strict,
				fastStream,
				nil,
				false,
			)
		},
	}

	cmd.Flags().BoolVar(&strict, "strict", false, "fail with strict route/field diagnostics on replay miss")
	cmd.Flags().BoolVar(&fastStream, "fast-stream", false, "skip SSE delta_ms sleeps during replay")
	cmd.Flags().StringVar(&configDir, "config-dir", "", "override directory for Root CA and merged CA bundle")
	cmd.Flags().BoolVar(&noTUI, "no-tui", false, "disable interactive TUI and emit concise console logs")
	return cmd
}

func runStandaloneProxy(
	cmd *cobra.Command,
	opts *rootOptions,
	forcedMode config.Mode,
	configDir string,
	noTUI bool,
	strict bool,
	fastStream bool,
	allowlist []string,
	allowlistSet bool,
) error {
	if opts.mode != "" && opts.mode != string(forcedMode) {
		return fmt.Errorf("%s command always runs in %s mode (cannot combine with --mode %q)", forcedMode, forcedMode, opts.mode)
	}
	cfg, found, err := loadAndOverrideConfig(cmd, opts)
	if err != nil {
		return err
	}
	cfg.Mode = forcedMode
	if allowlistSet {
		cfg.Proxy.Allowlist = allowlist
	}
	level, err := opts.effectiveLogLevel()
	if err != nil {
		return err
	}

	cfgPath := ""
	if found {
		cfgPath = opts.cfgPath
	}

	sigCtx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return app.RunProxy(sigCtx, app.ProxyOptions{
		Config:     cfg,
		ConfigPath: cfgPath,
		ConfigDir:  configDir,
		NoTUI:      noTUI,
		FastStream: fastStream,
		Strict:     strict,
		LogLevel:   level,
		Stdin:      cmd.InOrStdin(),
		LogWriter:  cmd.ErrOrStderr(),
	})
}

func newDoctorCmd(opts *rootOptions) *cobra.Command {
	var (
		configDir  string
		jsonOutput bool
		checkLLM   bool
	)

	cmd := &cobra.Command{
		Use:          "doctor",
		Short:        "Verify Root CA, proxy bundle, port binding, and runtime diagnostics",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			rep := doctor.Run(doctor.Options{
				ConfigPath:     opts.cfgPath,
				ExplicitConfig: cmd.Flags().Changed("config"),
				ConfigDir:      configDir,
				ModeOverride:   opts.mode,
				PortOverride:   opts.port,
				CheckLLM:       checkLLM,
			})

			if jsonOutput {
				if err := doctor.FormatJSON(cmd.OutOrStdout(), rep); err != nil {
					return err
				}
			} else {
				if err := doctor.FormatText(cmd.OutOrStdout(), rep); err != nil {
					return err
				}
			}

			if !rep.Healthy {
				return childExitError{code: 1}
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&configDir, "config-dir", "", "override directory for Root CA and merged CA bundle")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "emit machine-readable JSON diagnostics")
	cmd.Flags().BoolVar(&checkLLM, "check-llm", false, "ping the configured synthesis LLM provider directly")
	return cmd
}

func newScenarioCmd(opts *rootOptions) *cobra.Command {
	var (
		provider string
		apply    bool
		outPath  string
	)

	cmd := &cobra.Command{
		Use:           "scenario <description>",
		Short:         "Compile a plain-English fault/webhook scenario into validated YAML rules",
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, _, err := loadAndOverrideConfig(cmd, opts)
			if err != nil {
				return err
			}

			selectedProvider := cfg.Synthesis.Provider
			if provider != "" {
				selectedProvider = provider
			}

			cli, err := synth.NewHTTPClient(synth.ClientOptions{
				Provider: selectedProvider,
				Model:    cfg.Synthesis.Model,
				BaseURL:  os.Getenv("MOCKFORGE_LLM_BASE_URL"),
			})
			if err != nil {
				return err
			}
			compiler, err := synth.NewScenarioCompiler(cli, nil)
			if err != nil {
				return err
			}

			schemasDir := filepath.Join(cfg.Storage.Dir, "schemas")
			compiled, err := compiler.Compile(cmd.Context(), synth.CompileRequest{
				Prompt:     args[0],
				Config:     cfg,
				SchemasDir: schemasDir,
			})
			if err != nil {
				return err
			}

			for _, w := range compiled.Warnings {
				fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", w)
			}

			if outPath != "" {
				if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
					return fmt.Errorf("create output dir: %w", err)
				}
				if err := os.WriteFile(outPath, compiled.YAMLBytes, 0o644); err != nil {
					return fmt.Errorf("write scenario file %q: %w", outPath, err)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Wrote compiled scenario to %s\n", outPath)
			}

			if apply {
				if err := synth.ApplyScenarioToConfigFile(opts.cfgPath, compiled); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Applied compiled scenario rules to %s\n", opts.cfgPath)
			}

			if outPath == "" && !apply {
				_, _ = cmd.OutOrStdout().Write(compiled.YAMLBytes)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&provider, "provider", "", "override LLM provider (gemini|claude|openai)")
	cmd.Flags().BoolVar(&apply, "apply", false, "safely merge compiled rules into mockforge.yaml")
	cmd.Flags().StringVar(&outPath, "out", "", "write compiled scenario YAML to a dedicated file")
	return cmd
}

func newVerifyCmd(opts *rootOptions) *cobra.Command {
	var (
		hostFilter    string
		allowMutating bool
		strict        bool
		jsonOutput    bool
		scheme        string
	)

	cmd := &cobra.Command{
		Use:           "verify",
		Short:         "Check recorded cassettes for live upstream schema drift",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, _, err := loadAndOverrideConfig(cmd, opts)
			if err != nil {
				return err
			}

			st, err := store.Open(store.Options{
				Dir:    cfg.Storage.Dir,
				Format: cfg.Storage.Format,
			})
			if err != nil {
				return fmt.Errorf("open store: %w", err)
			}
			defer func() { _ = st.Close() }()

			var overrides map[string]string
			if rawOverride := strings.TrimSpace(os.Getenv("MOCKFORGE_VERIFY_BASE_URL")); rawOverride != "" && hostFilter != "" {
				overrides = map[string]string{hostFilter: rawOverride}
			}

			rep, err := verify.Run(cmd.Context(), verify.Options{
				Store:            st,
				Config:           cfg.Verify,
				HostFilter:       hostFilter,
				AllowMutating:    allowMutating,
				Strict:           strict,
				Scheme:           scheme,
				BaseURLOverrides: overrides,
			})
			if err != nil {
				return err
			}

			if jsonOutput {
				if err := verify.FormatJSON(cmd.OutOrStdout(), rep); err != nil {
					return err
				}
			} else {
				if err := verify.FormatText(cmd.OutOrStdout(), rep); err != nil {
					return err
				}
			}

			if !rep.Passed {
				return childExitError{code: 1}
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&hostFilter, "host", "", "filter verification to a single allowlisted host")
	cmd.Flags().BoolVar(&allowMutating, "allow-mutating", false, "allow re-sending non-idempotent POST/PUT/DELETE cassettes live")
	cmd.Flags().BoolVar(&strict, "strict", false, "exit non-zero when breaking drift or verification errors occur")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "emit machine-readable JSON drift report")
	cmd.Flags().StringVar(&scheme, "scheme", "https", "upstream URL scheme for live probes (https|http)")
	return cmd
}

func loadAndOverrideConfig(cmd *cobra.Command, opts *rootOptions) (config.Config, bool, error) {
	explicit := cmd.Flags().Changed("config")
	cfg, found, err := config.LoadOrDefault(opts.cfgPath, explicit)
	if err != nil {
		return cfg, found, err
	}
	if err := cfg.ApplyOverrides(opts.mode, opts.port); err != nil {
		return cfg, found, err
	}
	return cfg, found, nil
}

func extractWrapCommand(cmd *cobra.Command, args []string) ([]string, error) {
	dash := cmd.ArgsLenAtDash()
	var childArgs []string
	if dash >= 0 {
		childArgs = args[dash:]
	} else {
		childArgs = args
	}
	if len(childArgs) == 0 {
		return nil, errors.New("wrap requires a command after -- (example: mockforge wrap -- npm run dev)")
	}
	return childArgs, nil
}

func stubCmd(use, short, phase string) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		RunE: func(cmd *cobra.Command, args []string) error {
			return fmt.Errorf("%q is not implemented yet (scheduled for %s)", use, phase)
		},
	}
}
