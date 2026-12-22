package main

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// palette is the set of colours the console draws with. Empty strings mean
// "use the terminal's own colour" (the plain theme).
type palette struct {
	Brand          string `yaml:"brand"`
	Accent         string `yaml:"accent"`
	Database       string `yaml:"database"`
	Error          string `yaml:"error"`
	White          string `yaml:"white"`
	PaneBackground string `yaml:"pane_background"`
	Dim            string `yaml:"dim"`
}

type themeFile struct {
	Version int     `yaml:"version"`
	Name    string  `yaml:"name"`
	Palette palette `yaml:"palette"`
}

func defaultPalette() palette {
	return palette{
		Brand:          "#f1efe8",
		Accent:         "#a99cf5",
		Database:       "#6f63d6",
		Error:          "#f07178",
		White:          "#ffffff",
		PaneBackground: "#262626",
		Dim:            "245",
	}
}

func plainPalette() palette {
	return palette{}
}

func applyPalette(p palette) {
	cliBrand = p.Brand
	cliAccent = p.Accent
	cliDatabase = p.Database
	cliError = p.Error
	cliWhite = p.White
	paneBackground = p.PaneBackground
	dimColor = p.Dim
	applyTheme()
}

// resolveTheme loads the theme named by the -theme flag / HOARDDB_CONSOLE_THEME
// (a path to a YAML file, "plain" for no colour, or empty), falling back to
// ~/.hoarddb/console-theme.yml when it exists. It returns a warning instead of
// failing: a broken theme file never stops the console.
func resolveTheme(flagValue string) string {
	choice := flagValue
	if choice == "" {
		choice = os.Getenv("HOARDDB_CONSOLE_THEME")
	}
	if choice == "" {
		home, err := os.UserHomeDir()
		if err == nil {
			candidate := filepath.Join(home, ".hoarddb", "console-theme.yml")
			if _, err := os.Stat(candidate); err == nil {
				choice = candidate
			}
		}
	}

	p := defaultPalette()
	if choice == "" {
		applyPalette(p)
		return ""
	}
	if choice == "plain" {
		applyPalette(plainPalette())
		return ""
	}

	raw, err := os.ReadFile(choice)
	if err != nil {
		applyPalette(p)
		return fmt.Sprintf("theme %s could not be read (%v); using the built-in theme", choice, err)
	}
	var tf themeFile
	if err := yaml.Unmarshal(raw, &tf); err != nil {
		applyPalette(p)
		return fmt.Sprintf("theme %s is not valid YAML (%v); using the built-in theme", choice, err)
	}
	if tf.Version != 0 && tf.Version != 1 {
		applyPalette(p)
		return fmt.Sprintf("theme %s has unsupported version %d; using the built-in theme", choice, tf.Version)
	}
	// A partial file names only what it changes; the rest stays built-in.
	merge := func(dst *string, src string) {
		if src != "" {
			*dst = src
		}
	}
	merge(&p.Brand, tf.Palette.Brand)
	merge(&p.Accent, tf.Palette.Accent)
	merge(&p.Database, tf.Palette.Database)
	merge(&p.Error, tf.Palette.Error)
	merge(&p.White, tf.Palette.White)
	merge(&p.PaneBackground, tf.Palette.PaneBackground)
	merge(&p.Dim, tf.Palette.Dim)
	if err := validateColours(p); err != nil {
		applyPalette(defaultPalette())
		return fmt.Sprintf("theme %s: %v; using the built-in theme", choice, err)
	}
	applyPalette(p)
	return ""
}

// validateColours refuses an obviously malformed colour before lipgloss turns
// it into an unreadable escape sequence.
func validateColours(p palette) error {
	for name, value := range map[string]string{
		"brand": p.Brand, "accent": p.Accent, "database": p.Database,
		"error": p.Error, "white": p.White, "pane_background": p.PaneBackground, "dim": p.Dim,
	} {
		if value == "" {
			continue
		}
		if value[0] == '#' {
			if len(value) != 7 && len(value) != 4 {
				return fmt.Errorf("colour %s=%q is not #rrggbb or #rgb", name, value)
			}
			for _, r := range value[1:] {
				if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
					return fmt.Errorf("colour %s=%q is not a hex colour", name, value)
				}
			}
			continue
		}
		// Anything else must be an xterm-256 index.
		for _, r := range value {
			if r < '0' || r > '9' {
				return fmt.Errorf("colour %s=%q must be #rrggbb or an xterm-256 number", name, value)
			}
		}
	}
	return nil
}
