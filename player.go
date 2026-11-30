package main

import (
	"fmt"
	"strings"

	"github.com/godbus/dbus/v5"
)

type PlayerState struct {
	Artist   string
	Title    string
	Status   string
	Position int64 // ms
}

const (
	mprisPrefix     = "org.mpris.MediaPlayer2"
	mprisPlayerPath = "/org/mpris/MediaPlayer2"
	mprisPlayerIface = "org.mpris.MediaPlayer2.Player"
	dbusPropsIface  = "org.freedesktop.DBus.Properties"
)

// getPlayerState читает MPRIS напрямую через D-Bus.
// Возвращает состояние активного плеера (первого в списке).
func getPlayerState() (*PlayerState, error) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, fmt.Errorf("session bus: %w", err)
	}

	// Ищем имена, начинающиеся с org.mpris.MediaPlayer2
	var names []string
	obj := conn.Object("org.freedesktop.DBus", "/org/freedesktop/DBus")
	call := obj.Call("org.freedesktop.DBus.ListNames", 0)
	if call.Err != nil {
		return nil, fmt.Errorf("list names: %w", call.Err)
	}
	if err := call.Store(&names); err != nil {
		return nil, fmt.Errorf("store names: %w", err)
	}

	var playerName string
	for _, n := range names {
		if strings.HasPrefix(n, mprisPrefix) && n != mprisPrefix {
			playerName = n
			break
		}
	}
	if playerName == "" {
		return nil, fmt.Errorf("no MPRIS player found")
	}

	playerObj := conn.Object(playerName, dbus.ObjectPath(mprisPlayerPath))

	// PlaybackStatus
	var status string
	if err := playerObj.Call(dbusPropsIface+".Get", 0, mprisPlayerIface, "PlaybackStatus").Store(&status); err != nil {
		return nil, fmt.Errorf("get status: %w", err)
	}

	// Metadata — сложный тип map[string]dbus.Variant
	var metadata map[string]dbus.Variant
	if err := playerObj.Call(dbusPropsIface+".Get", 0, mprisPlayerIface, "Metadata").Store(&metadata); err != nil {
		return nil, fmt.Errorf("get metadata: %w", err)
	}

	var artist, title string
	if v, ok := metadata["xesam:artist"]; ok {
		if arr, ok := v.Value().([]string); ok && len(arr) > 0 {
			artist = arr[0]
		}
	}
	if v, ok := metadata["xesam:title"]; ok {
		if s, ok := v.Value().(string); ok {
			title = s
		}
	}

	// Position (микросекунды)
	var posMicro int64
	if err := playerObj.Call(dbusPropsIface+".Get", 0, mprisPlayerIface, "Position").Store(&posMicro); err != nil {
		// Position может быть недоступен в некоторых плеерах — не фатально
		posMicro = 0
	}

	return &PlayerState{
		Artist:   artist,
		Title:    title,
		Status:   status,
		Position: posMicro / 1000,
	}, nil
}
