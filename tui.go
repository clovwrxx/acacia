package main

import (
	"fmt"
	"image/color"
	"math"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const (
	renderTick      = 16 * time.Millisecond
	syncTick        = 500 * time.Millisecond
	offsetStep      = 100
	offsetIndicator = 1 * time.Second
	posDriftLimit   = 600
	fadeDurMs       = 180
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
	mainLine      string
	backLine      string
	lyrics        *Lyrics
	lineIdx       int
	lastArtist    string
	lastTitle     string

	offsetMs    int64
	offsetUntil time.Time
	wordMode    bool

	basePos   int64
	baseTime  time.Time
	isPlaying bool

	// анимация появления/затухания
	lineShownAt  time.Time
	lineShownIdx int
	lineEndsAt   time.Time

	textColor string
	err       error
}

func newModel(offsetMs int64, textColor string) model {
	return model{
		offsetMs:     offsetMs,
		wordMode:     true,
		textColor:    textColor,
		lineShownIdx: -1,
	}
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

// parseHexColor — "#rrggbb" -> color.RGBA
func parseHexColor(s string) color.RGBA {
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 {
		return color.RGBA{255, 255, 255, 255}
	}
	r, _ := strconv.ParseUint(s[0:2], 16, 8)
	g, _ := strconv.ParseUint(s[2:4], 16, 8)
	b, _ := strconv.ParseUint(s[4:6], 16, 8)
	return color.RGBA{uint8(r), uint8(g), uint8(b), 255}
}

func lerpColor(a, b color.RGBA, t float64) color.RGBA {
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	return color.RGBA{
		R: uint8(float64(a.R) + (float64(b.R)-float64(a.R))*t),
		G: uint8(float64(a.G) + (float64(b.G)-float64(a.G))*t),
		B: uint8(float64(a.B) + (float64(b.B)-float64(a.B))*t),
		A: 255,
	}
}

// brightness — коэффициент яркости текста в текущий момент.
// Учитывает fade-in от lineShownAt и fade-out до lineEndsAt.
func (m model) brightness(now time.Time, shownAt, endsAt time.Time) float64 {
	if shownAt.IsZero() {
		return 1.0
	}
	inT := float64(now.Sub(shownAt)/time.Millisecond) / float64(fadeDurMs)
	if inT < 1.0 {
		if inT < 0 {
			inT = 0
		}
		return inT
	}
	if !endsAt.IsZero() {
		remaining := float64(endsAt.Sub(now)/time.Millisecond) / float64(fadeDurMs)
		if remaining < 1.0 {
			if remaining < 0 {
				remaining = 0
			}
			// плавная кривая — не линейный спад
			return math.Pow(remaining, 0.7)
		}
	}
	return 1.0
}

func (m *model) updateVisible(now time.Time) {
	if m.lyrics == nil {
		m.mainLine = ""
		m.backLine = ""
		return
	}
	pos := m.currentPosition(now)
	line := m.lyrics.GetLineAt(pos)
	if line == nil {
		m.mainLine = ""
		m.backLine = ""
		return
	}

	// определяем индекс текущей строки
	idx := -1
	for i := range m.lyrics.Lines {
		if m.lyrics.Lines[i].Start <= pos {
			idx = i
		} else {
			break
		}
	}
	if idx >= 0 && idx != m.lineShownIdx {
		m.lineShownIdx = idx
		m.lineShownAt = now
		// когда наступит следующая строка (для fade-out)
		var nextStart int64 = -1
		if idx+1 < len(m.lyrics.Lines) {
			nextStart = m.lyrics.Lines[idx+1].Start
		}
		if nextStart > 0 {
			// endsAt — момент смены строки минус offset в терминах локального времени
			// проще хранить как wallTime: now + (nextStart - pos)
			delta := nextStart - pos
			if delta < 0 {
				delta = 0
			}
			m.lineEndsAt = now.Add(time.Duration(delta) * time.Millisecond)
		} else {
			m.lineEndsAt = time.Time{}
		}
	}

	if m.wordMode {
		m.mainLine = line.VisibleWords(pos)
		m.backLine = line.VisibleBackWords(pos)
	} else {
		m.mainLine = line.Text
		m.backLine = line.BackText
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
			m.updateVisible(time.Now())
			return m, nil
		case "+", "=":
			m.offsetMs += offsetStep
			m.offsetUntil = time.Now().Add(offsetIndicator)
			m.updateVisible(time.Now())
			saveOffset(m.offsetMs)
			return m, tea.Tick(offsetIndicator, func(time.Time) tea.Msg { return clearOffsetMsg{} })
		case "-", "_":
			m.offsetMs -= offsetStep
			m.offsetUntil = time.Now().Add(offsetIndicator)
			m.updateVisible(time.Now())
			saveOffset(m.offsetMs)
			return m, tea.Tick(offsetIndicator, func(time.Time) tea.Msg { return clearOffsetMsg{} })
		case "0":
			m.offsetMs = 0
			m.offsetUntil = time.Now().Add(offsetIndicator)
			m.updateVisible(time.Now())
			saveOffset(m.offsetMs)
			return m, tea.Tick(offsetIndicator, func(time.Time) tea.Msg { return clearOffsetMsg{} })
		}

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tickMsg:
		now := time.Time(msg)
		m.updateVisible(now)
		return m, m.renderTick()

	case clearOffsetMsg:
		return m, nil

	case syncMsg:
		if msg.err != nil || msg.state == nil {
			return m, m.syncPlayer()
		}
		st := msg.state
		m.isPlaying = st.Status == "Playing"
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
			m.mainLine = ""
			m.backLine = ""
			m.lyrics = nil
			m.lineShownIdx = -1
			m.basePos = st.Position
			m.baseTime = now
			m.updateVisible(now)
			return m, tea.Batch(
				m.syncPlayer(),
				func() tea.Msg {
					ly, err := fetchLyrics(st.Artist, st.Title)
					return lyricsLoadedMsg{ly, err}
				},
			)
		}
		m.updateVisible(now)
		return m, m.syncPlayer()

	case lyricsLoadedMsg:
		if msg.err != nil {
			m.err = msg.err
			m.lyrics = nil
			m.mainLine = ""
			m.backLine = ""
			return m, nil
		}
		m.err = nil
		m.lyrics = msg.lyrics
		m.lineShownIdx = -1
		m.updateVisible(time.Now())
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

func (m model) View() string {
	now := time.Now()
	base := parseHexColor(m.textColor)
	bg := color.RGBA{0, 0, 0, 255}

	// главная строка
	main := m.mainLine
	if main == "" {
		main = ""
	}
	mainBright := m.brightness(now, m.lineShownAt, m.lineEndsAt)
	mainCol := lerpColor(bg, base, mainBright)

	// бэк-вокал: 65% яркости + курсив
	back := m.backLine
	backBright := m.brightness(now, m.lineShownAt, m.lineEndsAt) * 0.65
	backCol := lerpColor(bg, base, backBright)

	mainStyle := lipgloss.NewStyle().
		Align(lipgloss.Center).
		Bold(true).
		Width(m.width).Foreground(lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", mainCol.R, mainCol.G, mainCol.B)))
	backStyle := lipgloss.NewStyle().
		Align(lipgloss.Center).
		Italic(true).
		Width(m.width).Foreground(lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", backCol.R, backCol.G, backCol.B)))

	// вертикальный центр: main + пустая строка + back
	mainLineStr := mainStyle.Render(main)
	backLineStr := backStyle.Render(back)

	// считаем количество строк, чтобы центрировать блок по вертикали
	padTop := (m.height - 3) / 2
	if padTop < 0 {
		padTop = 0
	}
	var b strings.Builder
	for i := 0; i < padTop; i++ {
		b.WriteString("\n")
	}
	b.WriteString(mainLineStr)
	b.WriteString("\n")
	b.WriteString(backLineStr)

	out := b.String()

	if time.Now().Before(m.offsetUntil) {
		hint := fmt.Sprintf("offset: %+dms", m.offsetMs)
		out += "\n" + lipgloss.NewStyle().Faint(true).Width(m.width).Render(hint)
	}
	return out
}
