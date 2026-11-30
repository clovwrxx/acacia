package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"

	tea "github.com/charmbracelet/bubbletea"
)

func main() {
	fontFlag := flag.String("font", "", "font family for terminal")
	sizeFlag := flag.Int("size", 0, "font size for terminal")
	runFlag := flag.Bool("run", false, "internal flag: run the TUI directly")
	flag.Parse()

	cfg, err := loadOrCreateConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}

	font := cfg.FontFamily
	size := cfg.FontSize
	if *fontFlag != "" {
		font = *fontFlag
	}
	if *sizeFlag != 0 {
		size = *sizeFlag
	}

	if !*runFlag && (*fontFlag != "" || *sizeFlag != 0) {
		terminal := cfg.Terminal
		if terminal == "" {
			terminal = "kitty"
		}

		args := []string{
			"-o", fmt.Sprintf("font_family=%s", font),
			"-o", fmt.Sprintf("font_size=%d", size),
			"acacia", "--run",
		}
		cmd := exec.Command(terminal, args...)
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "failed to launch terminal: %v\n", err)
			os.Exit(1)
		}
		return
	}

	p := tea.NewProgram(newModel(), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "acacia error: %v\n", err)
		os.Exit(1)
	}
}
