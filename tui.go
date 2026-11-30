package main

import (
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const (
	renderTick      = 30 * time.Millisecond
	syncTick        = 500 * time.Millisecond
	offsetStep      = 100
	offsetIndicator = 1 * time.Second
	posDriftLimit   = 600 // мс: если расхождение больше — ресинк
)

type tickMsg time.Time

type syncMsg struct {
	state *PlayerState
	err   error
}

type lyricsLoadedMsg struct {
	lyrics *Lyrics
	err    error
}

type clearOffsetMsg struct{}

type model struct {
	width, height int
	currentLine   string
	lyrics        *Lyrics
	lastArtist    string
	lastTitle     string

	offsetMs    int64
	offsetUntil time.Time
	wordMode    bool // true = по словам, false = вся строка

	basePos   int64
	baseTime  time.Time
	isPlaying bool

	textColor string
	err       error
}

func newModel(offsetMs int64, textColor string) model {
	return model{offsetMs: offsetMs, wordMode: true, textColor: textColor}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(m.renderTick(), m.syncPlayer())
}

func (m model) renderTick() tea.Cmd {
	return tea.Tick(renderTick, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func (m model) syncPlayer() tea.Cmd {
	return tea.Tick(syncTick, func(t time.Time) tea.Msg {
		st, err := getPlayerState()
		return syncMsg{st, err}
	})
}

func (m model) currentPosition(now time.Time) int64 {
	pos := m.basePos
	if m.isPlaying {
		pos += int64(now.Sub(m.baseTime) / time.Millisecond)
	}
	pos += m.offsetMs
	if pos < 0 {
		pos = 0
	}
	return pos
}

func (m *model) updateVisibleLine(now time.Time) {
	if m.lyrics == nil {
		m.currentLine = ""
		return
	}
	pos := m.currentPosition(now)
	line := m.lyrics.GetLineAt(pos)
	if line == nil {
		m.currentLine = ""
		return
	}
	if m.wordMode {
		m.currentLine = line.VisibleWords(pos)
	} else {
		// вся строка целиком (даже до первого слова)
		m.currentLine = line.Text
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "w":
			m.wordMode = !m.wordMode
			m.updateVisibleLine(time.Now())
			return m, nil
		case "+", "=":
			m.offsetMs += offsetStep
			m.offsetUntil = time.Now().Add(offsetIndicator)
			m.updateVisibleLine(time.Now())
			saveOffset(m.offsetMs)
			return m, tea.Tick(offsetIndicator, func(time.Time) tea.Msg {
				return clearOffsetMsg{}
			})
		case "-", "_":
			m.offsetMs -= offsetStep
			m.offsetUntil = time.Now().Add(offsetIndicator)
			m.updateVisibleLine(time.Now())
			saveOffset(m.offsetMs)
			return m, tea.Tick(offsetIndicator, func(time.Time) tea.Msg {
				return clearOffsetMsg{}
			})
		case "0":
			m.offsetMs = 0
			m.offsetUntil = time.Now().Add(offsetIndicator)
			m.updateVisibleLine(time.Now())
			saveOffset(m.offsetMs)
			return m, tea.Tick(offsetIndicator, func(time.Time) tea.Msg {
				return clearOffsetMsg{}
			})
		}

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tickMsg:
		now := time.Time(msg)
		m.updateVisibleLine(now)
		return m, m.renderTick()

	case clearOffsetMsg:
		return m, nil

	case syncMsg:
		if msg.err != nil || msg.state == nil {
			return m, m.syncPlayer()
		}
		st := msg.state
		m.isPlaying = st.Status == "Playing"

		// Интерполяция: ресинк только при реальном скачке > posDriftLimit
		now := time.Now()
		expected := m.basePos
		if m.isPlaying {
			expected += int64(now.Sub(m.baseTime) / time.Millisecond)
		}
		if abs(st.Position-expected) > posDriftLimit {
			m.basePos = st.Position
			m.baseTime = now
		}

		if st.Artist != m.lastArtist || st.Title != m.lastTitle {
			m.lastArtist = st.Artist
			m.lastTitle = st.Title
			m.currentLine = ""
			m.lyrics = nil
			m.basePos = st.Position
			m.baseTime = now
			m.updateVisibleLine(now)
			return m, tea.Batch(
				m.syncPlayer(),
				func() tea.Msg {
					ly, err := fetchLyrics(st.Artist, st.Title)
					return lyricsLoadedMsg{ly, err}
				},
			)
		}
		m.updateVisibleLine(now)
		return m, m.syncPlayer()

	case lyricsLoadedMsg:
		if msg.err != nil {
			m.err = msg.err
			m.lyrics = nil
			m.currentLine = ""
			return m, nil
		}
		m.err = nil
		m.lyrics = msg.lyrics
		m.updateVisibleLine(time.Now())
		return m, nil
	}

	return m, nil
}

func abs(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}

var (
	textStyle = lipgloss.NewStyle().
			Align(lipgloss.Center, lipgloss.Center).
			Bold(true)
	offsetStyle = lipgloss.NewStyle().
			Faint(true).
			Align(lipgloss.Center)
)

func (m model) View() string {
	content := m.currentLine
	if content == "" {
		content = " "
	}

	ts := textStyle
	if m.textColor != "" {
		ts = ts.Foreground(lipgloss.Color(m.textColor))
	}

	main := ts.
		Width(m.width).
		Height(m.height).
		Render(content)

	if time.Now().Before(m.offsetUntil) {
		hint := fmt.Sprintf("offset: %+dms", m.offsetMs)
		return main + "\n" + offsetStyle.Width(m.width).Render(hint)
	}
	return main
}
