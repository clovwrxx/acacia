package main

import (
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

type Config struct {
	Terminal   string `toml:"terminal"`
	FontFamily string `toml:"font_family"`
	FontSize   int    `toml:"font_size"`
	OffsetMs   int64  `toml:"offset_ms"`
}

func defaultConfig() Config {
	return Config{
		Terminal:   "kitty",
		FontFamily: "JetBrainsMono Nerd Font",
		FontSize:   32,
		OffsetMs:   0,
	}
}

func configPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "acacia", "config.toml")
}

func loadOrCreateConfig() (Config, error) {
	cfg := defaultConfig()
	path := configPath()

	if _, err := os.Stat(path); os.IsNotExist(err) {
		os.MkdirAll(filepath.Dir(path), 0755)
		f, err := os.Create(path)
		if err != nil {
			return cfg, err
		}
		defer f.Close()
		if err := toml.NewEncoder(f).Encode(cfg); err != nil {
			return cfg, err
		}
		return cfg, nil
	}

	if _, err := toml.DecodeFile(path, &cfg); err != nil {
		return cfg, err
	}
	// offset_ms = 0 — валидное значение (нет смещения), ничего не подменяем.
	return cfg, nil
}
