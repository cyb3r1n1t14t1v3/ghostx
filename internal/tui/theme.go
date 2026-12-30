package tui

import "github.com/charmbracelet/lipgloss"

// palette is one theme's color set, used consistently across all views.
type palette struct {
	Fg      lipgloss.TerminalColor
	Dim     lipgloss.TerminalColor
	Accent  lipgloss.TerminalColor
	Up      lipgloss.TerminalColor // upload / outgoing traffic
	Down    lipgloss.TerminalColor // download / incoming traffic
	Err     lipgloss.TerminalColor
	Ok      lipgloss.TerminalColor
	SelBg   lipgloss.TerminalColor
	SelFg   lipgloss.TerminalColor
	BarFg   lipgloss.TerminalColor
	BarBg   lipgloss.TerminalColor
	TitleFg lipgloss.TerminalColor
}

var themes = map[string]palette{
	"dark": {
		Fg:      lipgloss.AdaptiveColor{Light: "#1a1b26", Dark: "#c0caf5"},
		Dim:     lipgloss.AdaptiveColor{Light: "#686f8f", Dark: "#565f89"},
		Accent:  lipgloss.AdaptiveColor{Light: "#3760bf", Dark: "#7aa2f7"},
		Up:      lipgloss.AdaptiveColor{Light: "#c64343", Dark: "#f7768e"},
		Down:    lipgloss.AdaptiveColor{Light: "#007197", Dark: "#73daca"},
		Err:     lipgloss.AdaptiveColor{Light: "#c64343", Dark: "#db4b4b"},
		Ok:      lipgloss.AdaptiveColor{Light: "#387051", Dark: "#9ece6a"},
		SelBg:   lipgloss.AdaptiveColor{Light: "#bfd3ff", Dark: "#33467c"},
		SelFg:   lipgloss.AdaptiveColor{Light: "#1a1b26", Dark: "#c0caf5"},
		BarFg:   lipgloss.AdaptiveColor{Light: "#1a1b26", Dark: "#c0caf5"},
		BarBg:   lipgloss.AdaptiveColor{Light: "#d5dce4", Dark: "#292e42"},
		TitleFg: lipgloss.AdaptiveColor{Light: "#3760bf", Dark: "#bb9af7"},
	},
	"light": {
		Fg:      lipgloss.AdaptiveColor{Light: "#1a1b26", Dark: "#1a1b26"},
		Dim:     lipgloss.AdaptiveColor{Light: "#686f8f", Dark: "#686f8f"},
		Accent:  lipgloss.AdaptiveColor{Light: "#3760bf", Dark: "#3760bf"},
		Up:      lipgloss.AdaptiveColor{Light: "#c64343", Dark: "#c64343"},
		Down:    lipgloss.AdaptiveColor{Light: "#007197", Dark: "#007197"},
		Err:     lipgloss.AdaptiveColor{Light: "#c64343", Dark: "#c64343"},
		Ok:      lipgloss.AdaptiveColor{Light: "#387051", Dark: "#387051"},
		SelBg:   lipgloss.AdaptiveColor{Light: "#bfd3ff", Dark: "#bfd3ff"},
		SelFg:   lipgloss.AdaptiveColor{Light: "#1a1b26", Dark: "#1a1b26"},
		BarFg:   lipgloss.AdaptiveColor{Light: "#1a1b26", Dark: "#1a1b26"},
		BarBg:   lipgloss.AdaptiveColor{Light: "#d5dce4", Dark: "#d5dce4"},
		TitleFg: lipgloss.AdaptiveColor{Light: "#7847bd", Dark: "#7847bd"},
	},
}

func paletteFor(name string) palette {
	if p, ok := themes[name]; ok {
		return p
	}
	return themes["dark"]
}
