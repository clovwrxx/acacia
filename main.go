package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"
)

const usageText = `acacia 0.3.0 — минималистичный TUI-плеер текстов песен

ИСПОЛЬЗОВАНИЕ:
  acacia [команда] [флаги]

КОМАНДЫ:
  commands, help         Показать этот список
  version                Показать версию

ФЛАГИ:
  --font "Name"          (требует --window) шрифт для нового окна
  --size N               (требует --window) размер шрифта
  --window               Перезапустить в новом окне kitty
  --offset N             Смещение текста в мс
  --clear-cache          Удалить кэш текстов и выйти
  --run                  Внутренний флаг
  --config               Показать путь к config.toml
  --version              Показать версию

КЛАВИШИ В TUI:
  q, Ctrl+C              Выход
  w                      Режим: слова / вся строка
  +  / =                 +100 мс
  -  / _                 -100 мс
  0                      Сброс offset

КОНФИГ:
  ~/.config/acacia/config.toml

  terminal    = "kitty"
  font_family = "JetBrainsMono Nerd Font"
  font_size   = 32
  offset_ms   = 0
  text_color  = "#ffffff"
`

const version = "0.3.0"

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

	fontFlag := flag.String("font", "", "font family (requires --window)")
	sizeFlag := flag.Int("size", 0, "font size (requires --window)")
	windowFlag := flag.Bool("window", false, "relaunch in new kitty window")
	offsetFlag := flag.Int64("offset", -9999999, "lyrics offset in ms")
	clearCacheFlag := flag.Bool("clear-cache", false, "clear lyrics cache and exit")
	runFlag := flag.Bool("run", false, "internal")
	configFlag := flag.Bool("config", false, "print config path")
	versionFlag := flag.Bool("version", false, "print version")
	flag.Usage = func() { fmt.Print(usageText) }
	flag.Parse()

	if *versionFlag {
		fmt.Println("acacia", version)
		return
	}

	if *clearCacheFlag {
		home, _ := os.UserHomeDir()
		dir := filepath.Join(home, ".cache", "acacia")
		entries, err := os.ReadDir(dir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "cache: %v\n", err)
			os.Exit(1)
		}
		n := 0
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			if filepath.Ext(e.Name()) == ".json" {
				os.Remove(filepath.Join(dir, e.Name()))
				n++
			}
		}
		fmt.Printf("cleared %d cache file(s) in %s\n", n, dir)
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

	offset := cfg.OffsetMs
	if *offsetFlag != -9999999 {
		offset = *offsetFlag
	}

	if !*runFlag && *windowFlag {
		font := cfg.FontFamily
		size := cfg.FontSize
		if *fontFlag != "" {
			font = *fontFlag
		}
		if *sizeFlag != 0 {
			size = *sizeFlag
		}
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

	if *fontFlag != "" || *sizeFlag != 0 {
		fmt.Fprintln(os.Stderr, "note: --font/--size require --window to take effect")
	}

	p := tea.NewProgram(newModel(offset, cfg.TextColor), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "acacia error: %v\n", err)
		os.Exit(1)
	}
}
