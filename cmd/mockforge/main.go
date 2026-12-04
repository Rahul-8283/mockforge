package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	if err := newRootCmd().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	var (
		cfgPath string
		mode    string
		port    int
	)

	root := &cobra.Command{
		Use:   "mockforge",
		Short: "Local TLS-terminating MITM proxy, record-replay engine & AI API virtualizer",
	}

	root.PersistentFlags().StringVarP(&cfgPath, "config", "c", "mockforge.yaml", "path to mockforge.yaml")
	root.PersistentFlags().StringVar(&mode, "mode", "", "override mode (auto|record|replay)")
	root.PersistentFlags().IntVar(&port, "port", 0, "override proxy listen port")

	root.AddCommand(
		&cobra.Command{
			Use:   "version",
			Short: "Print MockForge version metadata",
			Run: func(cmd *cobra.Command, args []string) {
				fmt.Printf("mockforge %s (commit %s, built %s)\n", version, commit, date)
			},
		},
		stubCmd("init", "Generate local ECDSA P-256 Root CA and starter config", "Phase 1"),
		stubCmd("doctor", "Verify Root CA, proxy bundle, port binding, and LLM connectivity", "Phase 1"),
		stubCmd("wrap", "Launch a dev command with scoped TLS proxy & CA environment", "Phase 1"),
		stubCmd("record", "Run proxy in explicit record mode", "Phase 2"),
		stubCmd("replay", "Run proxy in offline replay mode", "Phase 2"),
		stubCmd("scenario", "Compile natural-language fault scenario into YAML rules", "Phase 4"),
		stubCmd("verify", "Check recorded cassettes for live upstream schema drift", "Phase 5"),
	)

	return root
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
