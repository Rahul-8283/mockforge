package tui

import (
	"context"
	"fmt"
	"io"
	"os"

	tea "github.com/charmbracelet/bubbletea"
)

// Run launches the interactive Bubble Tea dashboard with alternate-screen isolation and
// guarantees cursor/raw-terminal restoration on exit, context cancellation, or panic recovery.
func Run(ctx context.Context, opts Options, in io.Reader, out io.Writer) (err error) {
	if out == nil {
		out = os.Stdout
	}
	if in == nil {
		in = os.Stdin
	}

	defer func() {
		if r := recover(); r != nil {
			// Best-effort terminal cleanup (exit alt screen + show cursor) if Bubble Tea panics.
			_, _ = fmt.Fprint(out, "\x1b[?1049l\x1b[?25h\n")
			err = fmt.Errorf("tui panic recovered: %v", r)
		}
	}()

	p := tea.NewProgram(
		NewModel(opts),
		tea.WithAltScreen(),
		tea.WithInput(in),
		tea.WithOutput(out),
		tea.WithContext(ctx),
	)
	_, runErr := p.Run()
	return runErr
}
