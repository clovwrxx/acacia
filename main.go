package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"

	tea "github.com/charmbracelet/bubbletea"
)

const usageText = `acacia — минималистичный TUI-плеер текстов песен (D-Bus MPRIS)

ИСПОЛЬЗОВАНИЕ:
  acacia [команда] [флаги]

КОМАНДЫ:
  commands, help         Показать этот список
  version                Показать версию

ФЛАГИ:
  --font "Name"          (требует --window) шрифт для нового окна терминала
  --size N               (требует --window) размер шрифта
  --window               Перезапустить TUI в новом окне kitty с заданным шрифтом
  --offset N             Смещение текста в мс (перекрывает config.toml)
  --run                  Внутренний флаг
  --config               Показать путь к config.toml
  --version              Показать версию

КЛАВИШИ В TUI:
  q, Ctrl+C              Выход
  w                      Переключить режим: по словам / вся строка
  +  / =                 Сдвинуть текст вперёд на +100 мс
  -  / _                 Сдвинуть текст назад на -100 мс
  0                      Сбросить offset в 0

КОНФИГ:
  ~/.config/acacia/config.toml

  terminal    = "kitty"
  font_family = "JetBrainsMono Nerd Font"
  font_size   = 32
  offset_ms   = 0
  text_color  = "#ffffff"
`

const version = "0.2.0"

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
	windowFlag := flag.Bool("window", false, "relaunch in new kitty window with font/size")
	offsetFlag := flag.Int64("offset", -9999999, "lyrics offset in ms")
	runFlag := flag.Bool("run", false, "internal: run TUI directly")
	configFlag := flag.Bool("config", false, "print config path")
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

	offset := cfg.OffsetMs
	if *offsetFlag != -9999999 {
		offset = *offsetFlag
	}

	// Перезапуск окна — только по явному --window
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

	// Без --window флаги --font/--size не действуют
	if *fontFlag != "" || *sizeFlag != 0 {
		fmt.Fprintln(os.Stderr, "note: --font/--size require --window to take effect")
	}

	p := tea.NewProgram(newModel(offset, cfg.TextColor), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "acacia error: %v\n", err)
		os.Exit(1)
	}
}
