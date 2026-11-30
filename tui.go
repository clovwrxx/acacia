package main

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type tickMsg time.Time

type stateChangedMsg struct {
	state *PlayerState
	err   error
}

type lyricsLoadedMsg struct {
	lyrics *Lyrics
	err    error
}

type model struct {
	width, height int
	currentLine   string
	lyrics        *Lyrics
	lastArtist    string
	lastTitle     string
	playerState   *PlayerState
	err           error
}

func newModel() model {
	return model{}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(m.tick(), m.pollPlayer())
}

func (m model) tick() tea.Cmd {
	return tea.Tick(45*time.Millisecond, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func (m model) pollPlayer() tea.Cmd {
	return func() tea.Msg {
		st, err := getPlayerState()
		return stateChangedMsg{st, err}
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		}

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tickMsg:
		return m, tea.Batch(m.tick(), m.pollPlayer())

	case stateChangedMsg:
		if msg.err != nil || msg.state == nil {
			return m, nil
		}
		st := msg.state
		m.playerState = st

		if st.Status == "Playing" {
			if st.Artist != m.lastArtist || st.Title != m.lastTitle {
				m.lastArtist = st.Artist
				m.lastTitle = st.Title
				m.currentLine = ""
				m.lyrics = nil

				return m, func() tea.Msg {
					ly, err := fetchLyrics(st.Artist, st.Title)
					return lyricsLoadedMsg{ly, err}
				}
			}

			if m.lyrics != nil {
				line := m.lyrics.GetLineAt(st.Position)
				if line != nil {
					m.currentLine = line.VisibleWords(st.Position)
				} else {
					m.currentLine = ""
				}
			}
		}
		return m, nil

	case lyricsLoadedMsg:
		if msg.err != nil {
			m.err = msg.err
			m.lyrics = nil
			m.currentLine = ""
			return m, nil
		}
		m.err = nil
		m.lyrics = msg.lyrics
		if m.playerState != nil {
			line := m.lyrics.GetLineAt(m.playerState.Position)
			if line != nil {
				m.currentLine = line.VisibleWords(m.playerState.Position)
			}
		}
		return m, nil
	}

	return m, nil
}

var textStyle = lipgloss.NewStyle().
	Align(lipgloss.Center, lipgloss.Center).
	Bold(true)

func (m model) View() string {
	content := m.currentLine
	if content == "" {
		content = " "
	}
	return textStyle.
		Width(m.width).
		Height(m.height).
		Render(content)
}
