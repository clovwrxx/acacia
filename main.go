package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"

	tea "github.com/charmbracelet/bubbletea"
)

const usageText = `acacia — минималистичный TUI-плеер текстов песен

ИСПОЛЬЗОВАНИЕ:
  acacia [команда] [флаги]

КОМАНДЫ:
  commands, help         Показать этот список команд и флагов
  version                Показать версию

ФЛАГИ:
  --font "Name"          Семейство шрифта терминала
  --size N               Размер шрифта терминала
  --offset N             Смещение текста в мс (перекрывает config.toml)
  --run                  Внутренний флаг: запустить TUI напрямую
  --config               Показать путь к config.toml
  --version              Показать версию

КЛАВИШИ В TUI:
  q, Ctrl+C              Выход
  +  / =                 Сдвинуть текст вперёд на +100 мс
  -  / _                 Сдвинуть текст назад на -100 мс
  0                      Сбросить offset в 0

КОНФИГ:
  ~/.config/acacia/config.toml

  terminal    = "kitty"
  font_family = "JetBrainsMono Nerd Font"
  font_size   = 32
  offset_ms   = 0
`

const version = "0.1.1"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "commands", "help", "-h", "--help":
			fmt.Print(usageText)
			return
		case "version", "-v", "--version":
			fmt.Println("acacia", version)
			return
		}
	}

	fontFlag := flag.String("font", "", "font family for terminal")
	sizeFlag := flag.Int("size", 0, "font size for terminal")
	offsetFlag := flag.Int64("offset", -9999999, "lyrics offset in ms (overrides config)")
	runFlag := flag.Bool("run", false, "internal: run TUI directly")
	configFlag := flag.Bool("config", false, "print path to config.toml")
	versionFlag := flag.Bool("version", false, "print version")
	flag.Usage = func() { fmt.Print(usageText) }
	flag.Parse()

	if *versionFlag {
		fmt.Println("acacia", version)
		return
	}

	cfg, err := loadOrCreateConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}

	if *configFlag {
		fmt.Println(configPath())
		return
	}

	font := cfg.FontFamily
	size := cfg.FontSize
	offset := cfg.OffsetMs
	if *fontFlag != "" {
		font = *fontFlag
	}
	if *sizeFlag != 0 {
		size = *sizeFlag
	}
	if *offsetFlag != -9999999 {
		offset = *offsetFlag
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
		if *offsetFlag != -9999999 {
			args = append(args, "--offset", fmt.Sprintf("%d", *offsetFlag))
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

	p := tea.NewProgram(newModel(offset), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "acacia error: %v\n", err)
		os.Exit(1)
	}
}
