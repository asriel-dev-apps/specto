package styles

import "charm.land/lipgloss/v2"

type Theme struct {
	Name      string
	File      lipgloss.Style
	Hunk      lipgloss.Style
	Add       lipgloss.Style
	Delete    lipgloss.Style
	Context   lipgloss.Style
	Header    lipgloss.Style
	Selected  lipgloss.Style
	Status    lipgloss.Style
	Critical  lipgloss.Style
	High      lipgloss.Style
	Medium    lipgloss.Style
	Low       lipgloss.Style
	Separator lipgloss.Style
	Empty     lipgloss.Style
}

func Dark() Theme {
	return Theme{
		Name:      "dark",
		File:      lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12")),
		Hunk:      lipgloss.NewStyle().Foreground(lipgloss.Color("13")),
		Add:       lipgloss.NewStyle().Foreground(lipgloss.Color("2")),
		Delete:    lipgloss.NewStyle().Foreground(lipgloss.Color("1")),
		Context:   lipgloss.NewStyle(),
		Header:    lipgloss.NewStyle().Bold(true),
		Selected:  lipgloss.NewStyle().Foreground(lipgloss.Color("10")),
		Status:    lipgloss.NewStyle().Foreground(lipgloss.Color("8")),
		Critical:  lipgloss.NewStyle().Foreground(lipgloss.Color("9")),
		High:      lipgloss.NewStyle().Foreground(lipgloss.Color("1")),
		Medium:    lipgloss.NewStyle().Foreground(lipgloss.Color("11")),
		Low:       lipgloss.NewStyle().Foreground(lipgloss.Color("12")),
		Separator: lipgloss.NewStyle().Foreground(lipgloss.Color("8")),
		Empty:     lipgloss.NewStyle().Foreground(lipgloss.Color("8")),
	}
}

func Light() Theme {
	return Theme{
		Name:      "light",
		File:      lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("25")),
		Hunk:      lipgloss.NewStyle().Foreground(lipgloss.Color("90")),
		Add:       lipgloss.NewStyle().Foreground(lipgloss.Color("28")),
		Delete:    lipgloss.NewStyle().Foreground(lipgloss.Color("124")),
		Context:   lipgloss.NewStyle().Foreground(lipgloss.Color("240")),
		Header:    lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("232")),
		Selected:  lipgloss.NewStyle().Foreground(lipgloss.Color("22")).Bold(true),
		Status:    lipgloss.NewStyle().Foreground(lipgloss.Color("244")),
		Critical:  lipgloss.NewStyle().Foreground(lipgloss.Color("88")).Bold(true),
		High:      lipgloss.NewStyle().Foreground(lipgloss.Color("124")),
		Medium:    lipgloss.NewStyle().Foreground(lipgloss.Color("130")),
		Low:       lipgloss.NewStyle().Foreground(lipgloss.Color("25")),
		Separator: lipgloss.NewStyle().Foreground(lipgloss.Color("245")),
		Empty:     lipgloss.NewStyle().Foreground(lipgloss.Color("248")),
	}
}

func ByName(name string) Theme {
	if name == "light" {
		return Light()
	}
	return Dark()
}
