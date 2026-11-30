package main

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type PlayerState struct {
	Artist   string
	Title    string
	Status   string
	Position int64
}

func getPlayerState() (*PlayerState, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	cmd := exec.CommandContext(ctx, "playerctl", "metadata", "--format",
		"{{status}}\t{{artist}}\t{{title}}\t{{position}}")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("playerctl: %w", err)
	}

	parts := strings.Split(strings.TrimSpace(string(out)), "\t")
	if len(parts) < 4 {
		return nil, fmt.Errorf("unexpected playerctl output: %s", string(out))
	}

	pos, _ := strconv.ParseInt(parts[3], 10, 64)
	if pos > 0 {
		pos = pos / 1000
	}

	return &PlayerState{
		Status:   parts[0],
		Artist:   parts[1],
		Title:    parts[2],
		Position: pos,
	}, nil
}
