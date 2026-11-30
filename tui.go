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
	wordFadeMs      = 120
	backFadeMs      = 250
	backHoldMs      = 1800 // минимум после последнего слова бэка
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

// слово с временем появления для анимации
type renderedWord struct {
	Text      string
	Appeared  time.Time
	Timestamp int64
}

type model struct {
	width, height int
	lyrics        *Lyrics
	lineIdx       int
	lastArtist    string
	lastTitle     string

	// главная строка
	mainWords   []renderedWord
	mainWordAt  time.Time // когда появилось последнее слово
	lineShownAt time.Time
	lineEndsAt  time.Time
	mainText    string

	// бэк-вокал (живёт дольше)
	backWords   []renderedWord
	backShownAt time.Time
	backEndsAt  time.Time
	backText    string

	offsetMs    int64
	offsetUntil time.Time
	wordMode    bool

	basePos   int64
	baseTime  time.Time
	isPlaying bool

	textColor string
	err       error
}

func newModel(offsetMs int64, textColor string) model {
	return model{
		offsetMs:  offsetMs,
		wordMode:  true,
		textColor: textColor,
		lineIdx:   -1,
	}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(m.renderTick(), m.syncPlayer())
}

func (m model) renderTick() tea.Cmd {
	return tea.Tick(renderTick, func(t time.Time) tea.Msg { return tickMsg(t) })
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

func hex(c color.RGBA) lipgloss.Color { return lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)) }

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

func smoothstep(t float64) float64 {
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	return t * t * (3 - 2*t)
}

// transitionBrightness — fade-in от start по fadeMs + fade-out до end за fadeMs.
func transitionBrightness(now, start, end time.Time, fadeIn, fadeOut time.Duration) float64 {
	k := 1.0
	if !start.IsZero() {
		elapsed := now.Sub(start)
		if elapsed < fadeIn {
			k = smoothstep(float64(elapsed) / float64(fadeIn))
		}
	}
	if !end.IsZero() {
		remaining := end.Sub(now)
		if remaining < fadeOut {
			out := smoothstep(float64(remaining) / float64(fadeOut))
			if out < k {
				k = out
			}
		}
	}
	return k
}

// обновляем видимые слова основной строки
func (m *model) updateMainLine(now time.Time, pos int64, line *Line) {
	if line == nil {
		m.mainWords = nil
		m.mainText = ""
		return
	}
	// режим «вся строка» — все слова сразу
	if !m.wordMode {
		m.mainText = line.Text
		// синхронизируем fade-in с началом строки
		if m.lineShownAt.IsZero() || m.lineShownAt.Before(now.Add(-time.Duration(fadeDurMs)*time.Millisecond)) && m.lineShownAt.Equal(now) {
			// noop
		}
		m.mainWords = nil
		return
	}
	m.mainText = ""

	visible := make([]renderedWord, 0, len(line.Words))
	for _, w := range line.Words {
		if w.Time <= pos {
			visible = append(visible, renderedWord{
				Text:      w.Text,
				Timestamp: w.Time,
			})
		}
	}
	// обновляем appeared-время: если слова не было в m.mainWords — ставим now
	prev := make(map[int64]time.Time, len(m.mainWords))
	for _, w := range m.mainWords {
		prev[w.Timestamp] = w.Appeared
	}
	for i := range visible {
		if ap, ok := prev[visible[i].Timestamp]; ok {
			visible[i].Appeared = ap
		} else {
			// новое слово — анимируем с текущего момента
			// но не позже «времени его появления по таймлайну»
			delayMs := pos - visible[i].Timestamp
			appeared := now.Add(-time.Duration(delayMs) * time.Millisecond)
			// не даём уйти в прошлое дальше wordFadeMs
			if now.Sub(appeared) > time.Duration(wordFadeMs)*time.Millisecond {
				appeared = now.Add(-time.Duration(wordFadeMs) * time.Millisecond)
			}
			visible[i].Appeared = appeared
		}
	}
	m.mainWords = visible
}

// обновляем бэк-вокал
func (m *model) updateBack(now time.Time, pos int64, line *Line) {
	// Если бэк ещё «жив» и текущая строка не имеет своего бэка —
	// не трогаем существующий backWords, пока не истечёт backEndsAt.
	if line == nil || len(line.BackWords) == 0 {
		if !m.backEndsAt.IsZero() && now.Before(m.backEndsAt) {
			return
		}
		m.backWords = nil
		m.backText = ""
		return
	}

	// Появился новый бэк — начинаем с нуля
	if !m.backShownAt.IsZero() && m.backShownAt.Before(now) && !m.backWordsBelongTo(line) {
		// новый бэк для этой строки
	}

	visible := make([]renderedWord, 0, len(line.BackWords))
	for _, w := range line.BackWords {
		if w.Time <= pos {
			visible = append(visible, renderedWord{Text: w.Text, Timestamp: w.Time})
		}
	}
	prev := make(map[int64]time.Time, len(m.backWords))
	for _, w := range m.backWords {
		prev[w.Timestamp] = w.Appeared
	}
	for i := range visible {
		if ap, ok := prev[visible[i].Timestamp]; ok {
			visible[i].Appeared = ap
		} else {
			delayMs := pos - visible[i].Timestamp
			appeared := now.Add(-time.Duration(delayMs) * time.Millisecond)
			if now.Sub(appeared) > time.Duration(wordFadeMs)*time.Millisecond {
				appeared = now.Add(-time.Duration(wordFadeMs) * time.Millisecond)
			}
			visible[i].Appeared = appeared
		}
	}

	// пересчитываем время окончания бэка: max(lastBackWord + backHoldMs, конец строки)
	if len(line.BackWords) > 0 {
		lastBack := line.BackWords[len(line.BackWords)-1].Time
		posForEnd := lastBack
		if posForEnd < pos {
			posForEnd = pos
		}
		holdUntilMs := lastBack + backHoldMs
		delta := holdUntilMs - pos
		if delta < 0 {
			delta = 0
		}
		newEndsAt := now.Add(time.Duration(delta) * time.Millisecond)
		if m.backEndsAt.IsZero() || newEndsAt.After(m.backEndsAt) || !m.backWordsBelongTo(line) {
			m.backEndsAt = newEndsAt
		}
	}
	if m.backShownAt.IsZero() || !m.backWordsBelongTo(line) {
		m.backShownAt = now
	}
	m.backWords = visible
	m.backText = line.BackText
}

func (m *model) backWordsBelongTo(line *Line) bool {
	// грубая эвристика: сравниваем текст
	return m.backText == line.BackText
}

func (m *model) updateVisible(now time.Time) {
	if m.lyrics == nil {
		m.mainWords = nil
		m.mainText = ""
		if !m.backEndsAt.IsZero() && now.Before(m.backEndsAt) {
			return
		}
		m.backWords = nil
		m.backText = ""
		return
	}
	pos := m.currentPosition(now)
	line := m.lyrics.GetLineAt(pos)

	// индекс текущей строки
	idx := -1
	for i := range m.lyrics.Lines {
		if m.lyrics.Lines[i].Start <= pos {
			idx = i
		} else {
			break
		}
	}
	if idx >= 0 && idx != m.lineIdx {
		m.lineIdx = idx
		m.lineShownAt = now
		// время конца основной строки — начало следующей
		if idx+1 < len(m.lyrics.Lines) {
			nextStart := m.lyrics.Lines[idx+1].Start
			delta := nextStart - pos
			if delta < 0 {
				delta = 0
			}
			m.lineEndsAt = now.Add(time.Duration(delta) * time.Millisecond)
		} else {
			m.lineEndsAt = time.Time{}
		}
	}

	m.updateMainLine(now, pos, line)
	m.updateBack(now, pos, line)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "w":
			m.wordMode = !m.wordMode
			// сбрасываем appeared-времена, чтобы показать/скрыть корректно
			m.mainWords = nil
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
			m.mainWords = nil
			m.mainText = ""
			m.backWords = nil
			m.backText = ""
			m.lyrics = nil
			m.lineIdx = -1
			m.backEndsAt = time.Time{}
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
			return m, nil
		}
		m.err = nil
		m.lyrics = msg.lyrics
		m.lineIdx = -1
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

// рендерит одну строку со словами, учитывая per-word fade-in
func renderWords(words []renderedWord, now time.Time, col color.RGBA, bold, italic bool) string {
	if len(words) == 0 {
		return ""
	}
	base := color.RGBA{0, 0, 0, 255}
	var b strings.Builder
	for i, w := range words {
		if i > 0 {
			b.WriteString(" ")
		}
		k := transitionBrightness(
			now,
			w.Appeared,
			time.Time{}, // fade-out не per-word
			time.Duration(wordFadeMs)*time.Millisecond,
			0,
		)
		c := lerpColor(base, col, k)
		st := lipgloss.NewStyle().Foreground(hex(c))
		if bold {
			st = st.Bold(true)
		}
		if italic {
			st = st.Italic(true)
		}
		b.WriteString(st.Render(w.Text))
	}
	return b.String()
}

func (m model) View() string {
	now := time.Now()
	base := parseHexColor(m.textColor)

	// ===== основная строка =====
	var mainRendered string
	if !m.wordMode {
		// вся строка целиком с общим fade-in/fade-out
		k := transitionBrightness(now, m.lineShownAt, m.lineEndsAt,
			time.Duration(fadeDurMs)*time.Millisecond,
			time.Duration(fadeDurMs)*time.Millisecond)
		c := lerpColor(color.RGBA{0, 0, 0, 255}, base, k)
		mainRendered = lipgloss.NewStyle().Align(lipgloss.Center).Width(m.width).Bold(true).Foreground(hex(c)).Render(m.mainText)
	} else {
		// per-word fade-in
		wordsStr := renderWords(m.mainWords, now, base, true, false)
		// лёгкий fade-out всей строки ближе к концу
		if !m.lineEndsAt.IsZero() {
			remaining := m.lineEndsAt.Sub(now)
			if remaining < time.Duration(fadeDurMs)*time.Millisecond && remaining >= 0 {
				k := smoothstep(float64(remaining) / float64(time.Duration(fadeDurMs)*time.Millisecond))
				faded := lipgloss.NewStyle().
					Foreground(hex(lerpColor(color.RGBA{0, 0, 0, 255}, base, k))).
					Align(lipgloss.Center).Width(m.width).
					Bold(true)
				mainRendered = faded.Render(plainWords(m.mainWords))
			} else {
				mainRendered = lipgloss.NewStyle().Align(lipgloss.Center).Width(m.width).Render(wordsStr)
			}
		} else {
			mainRendered = lipgloss.NewStyle().Align(lipgloss.Center).Width(m.width).Render(wordsStr)
		}
	}

	// ===== бэк-вокал =====
	var backRendered string
	if len(m.backWords) > 0 {
		backCol := lerpColor(color.RGBA{0, 0, 0, 255}, base, 0.65)
		// общий fade-in/fade-out бэка
		backK := transitionBrightness(now, m.backShownAt, m.backEndsAt,
			time.Duration(fadeDurMs)*time.Millisecond,
			time.Duration(backFadeMs)*time.Millisecond)
		scaledCol := lerpColor(color.RGBA{0, 0, 0, 255}, backCol, backK)
		wordsStr := renderWordsWithBase(m.backWords, now, backCol, scaledCol, true)
		backRendered = lipgloss.NewStyle().Align(lipgloss.Center).Width(m.width).Italic(true).Render(wordsStr)
	}

	// ===== вертикальное центрирование =====
	padTop := (m.height - 3) / 2
	if padTop < 0 {
		padTop = 0
	}
	var out strings.Builder
	for i := 0; i < padTop; i++ {
		out.WriteString("\n")
	}
	out.WriteString(mainRendered)
	out.WriteString("\n")
	out.WriteString(backRendered)

	res := out.String()

	if time.Now().Before(m.offsetUntil) {
		hint := fmt.Sprintf("offset: %+dms", m.offsetMs)
		res += "\n" + lipgloss.NewStyle().Faint(true).Width(m.width).Render(hint)
	}
	return res
}

func plainWords(words []renderedWord) string {
	parts := make([]string, len(words))
	for i, w := range words {
		parts[i] = w.Text
	}
	return strings.Join(parts, " ")
}

// renderWordsWithBase рендерит слова с per-word fade-in, но базовым цветом scaledCol
// (уже с учётом общего fade бэка).
func renderWordsWithBase(words []renderedWord, now time.Time, fullCol, scaledCol color.RGBA, italic bool) string {
	var b strings.Builder
	for i, w := range words {
		if i > 0 {
			b.WriteString(" ")
		}
		k := transitionBrightness(now, w.Appeared, time.Time{},
			time.Duration(wordFadeMs)*time.Millisecond, 0)
		// интерполируем от фона к scaledCol (уже потушенному)
		c := lerpColor(color.RGBA{0, 0, 0, 255}, scaledCol, k)
		st := lipgloss.NewStyle().Foreground(hex(c))
		if italic {
			st = st.Italic(true)
		}
		b.WriteString(st.Render(w.Text))
	}
	return b.String()
}

var _ = math.Pow
