package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"

	tea "github.com/charmbracelet/bubbletea"
)

func main() {
	theme := flag.String("theme", "", "prompt theme: a path to a theme.yml, or 'plain' for no colour (env: HOARDDB_CONSOLE_THEME)")
	flag.Parse()
	if warning := resolveTheme(*theme); warning != "" {
		fmt.Fprintln(os.Stderr, "hoarddb-console:", warning)
	}

	// The driver logs to stderr by default, which would draw over the screen.
	slog.SetDefault(slog.New(slog.DiscardHandler))

	p := tea.NewProgram(newModel(), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "hoarddb-console:", err)
		os.Exit(1)
	}
}
