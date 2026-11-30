package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

type lrclibResponse struct {
	SyncedLyrics string `json:"syncedLyrics"`
}

type searchResult struct {
	SyncedLyrics string `json:"syncedLyrics"`
}

type Word struct {
	Text string
	Time int64
}

// Line — основная строка + независимый бэк-вокал
type Line struct {
	Start     int64
	Words     []Word // основной текст
	BackWords []Word // бэк-вокал (в скобках)
	Text      string // основной текст целиком
	BackText  string // бэк-вокал целиком
}

type Lyrics struct {
	Lines []Line
}

const endBufferMs = 350

var cacheDir = func() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "acacia")
}()

// строка: один или несколько [mm:ss.xx] подряд, затем текст
var multiLineRegex = regexp.MustCompile(`^((?:\[\d{2}:\d{2}\.\d{2,3}\])+)(.*)$`)
var singleTsRegex = regexp.MustCompile(`\[(\d{2}):(\d{2})\.(\d{2,3})\]`)
var wordRegex = regexp.MustCompile(`<(\d{2}):(\d{2})\.(\d{2,3})>([^<]*)`)
var parenRegex = regexp.MustCompile(`\([^)]*\)`)

func cleanTrackName(title string) string {
	reParen := regexp.MustCompile(`\s*\([^)]*\)`)
	title = reParen.ReplaceAllString(title, "")
	reBracket := regexp.MustCompile(`\s*\[[^\]]*\]`)
	title = reBracket.ReplaceAllString(title, "")
	reDash := regexp.MustCompile(`\s+-\s+.*$`)
	title = reDash.ReplaceAllString(title, "")
	return strings.TrimSpace(title)
}

func fetchLyrics(artist, title string) (*Lyrics, error) {
	cacheFile := filepath.Join(cacheDir, sanitizeFilename(artist)+" - "+sanitizeFilename(title)+".json")
	if data, err := os.ReadFile(cacheFile); err == nil {
		var l Lyrics
		if err := json.Unmarshal(data, &l); err == nil {
			return &l, nil
		}
	}

	// точный /api/get
	u := fmt.Sprintf("https://lrclib.net/api/get?artist_name=%s&track_name=%s",
		url.QueryEscape(artist), url.QueryEscape(title))
	resp, err := http.Get(u)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == 200 {
			var lr lrclibResponse
			if err := json.NewDecoder(resp.Body).Decode(&lr); err == nil && lr.SyncedLyrics != "" {
				if ly, err := parseLRC(lr.SyncedLyrics); err == nil {
					saveCache(cacheFile, ly)
					return ly, nil
				}
			}
		}
	}

	// фоллбэк: /api/search с очищенным названием
	cleanTitle := cleanTrackName(title)
	if cleanTitle == "" {
		cleanTitle = title
	}
	q := fmt.Sprintf("%s %s", artist, cleanTitle)
	searchURL := fmt.Sprintf("https://lrclib.net/api/search?q=%s", url.QueryEscape(q))
	sresp, err := http.Get(searchURL)
	if err != nil {
		return nil, fmt.Errorf("search failed: %w", err)
	}
	defer sresp.Body.Close()
	if sresp.StatusCode != 200 {
		return nil, fmt.Errorf("search returned %d", sresp.StatusCode)
	}
	var results []searchResult
	if err := json.NewDecoder(sresp.Body).Decode(&results); err != nil {
		return nil, fmt.Errorf("search decode: %w", err)
	}
	for _, r := range results {
		if r.SyncedLyrics == "" {
			continue
		}
		ly, err := parseLRC(r.SyncedLyrics)
		if err != nil {
			continue
		}
		saveCache(cacheFile, ly)
		return ly, nil
	}
	return nil, fmt.Errorf("no synced lyrics for %q / %q", artist, title)
}

func saveCache(path string, ly *Lyrics) {
	os.MkdirAll(cacheDir, 0755)
	data, _ := json.Marshal(ly)
	os.WriteFile(path, data, 0644)
}

func sanitizeFilename(s string) string {
	re := regexp.MustCompile(`[^\w\-_. ]`)
	return re.ReplaceAllString(s, "_")
}

func parseSingleTs(parts []string) int64 {
	min, _ := strconv.ParseInt(parts[1], 10, 64)
	sec, _ := strconv.ParseInt(parts[2], 10, 64)
	msStr := parts[3]
	var ms int64
	if len(msStr) == 2 {
		ms, _ = strconv.ParseInt(msStr, 10, 64)
		ms *= 10
	} else {
		ms, _ = strconv.ParseInt(msStr, 10, 64)
	}
	return min*60*1000 + sec*1000 + ms
}

func parseWordTs(parts []string) int64 {
	min, _ := strconv.ParseInt(parts[1], 10, 64)
	sec, _ := strconv.ParseInt(parts[2], 10, 64)
	msStr := parts[3]
	var ms int64
	if len(msStr) == 2 {
		ms, _ = strconv.ParseInt(msStr, 10, 64)
		ms *= 10
	} else {
		ms, _ = strconv.ParseInt(msStr, 10, 64)
	}
	return min*60*1000 + sec*1000 + ms
}

// splitBacking вытаскивает (...)-фрагменты из строки.
// Возвращает: main (без скобок), back (содержимое скобок через пробел), hasBack.
func splitBacking(s string) (string, string, bool) {
	var backs []string
	main := parenRegex.ReplaceAllStringFunc(s, func(m string) string {
		inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(m, "("), ")"))
		if inner != "" {
			backs = append(backs, inner)
		}
		return ""
	})
	main = strings.TrimSpace(main)
	// схлопываем двойные пробелы
	main = strings.Join(strings.Fields(main), " ")
	back := strings.Join(backs, " ")
	return main, back, back != ""
}

// runeLen — длина слова для расчёта тайминга, кириллица считается посимвольно
func runeLen(s string) int {
	n := utf8.RuneCountInString(s)
	if n == 0 {
		return 1
	}
	return n
}

// distributeWords — равномерно распределяет слова между start и end (end — maxEnd).
// Первое слово появляется строго в start.
func distributeWords(text string, start, end int64, msPerWord int64) []Word {
	wordList := strings.Fields(text)
	if len(wordList) == 0 {
		return nil
	}
	if end <= start {
		end = start + 1
	}
	realDuration := end - start

	speakDuration := msPerWord * int64(len(wordList))
	if speakDuration > realDuration {
		speakDuration = realDuration
	}
	if speakDuration < 120 {
		speakDuration = 120
	}

	totalChars := 0
	for _, w := range wordList {
		totalChars += runeLen(w)
	}
	if totalChars == 0 {
		totalChars = 1
	}

	words := make([]Word, 0, len(wordList))
	words = append(words, Word{Text: wordList[0], Time: start})
	elapsed := runeLen(wordList[0])
	for _, w := range wordList[1:] {
		elapsed += runeLen(w)
		t := start + int64(float64(speakDuration)*float64(elapsed)/float64(totalChars))
		if t > end {
			t = end
		}
		words = append(words, Word{Text: w, Time: t})
	}
	return words
}

// parseWordsWithTags — если есть <mm:ss.xx> теги в тексте,
// возвращает слова с этими таймингами. Иначе nil.
func parseWordsWithTags(text string, lineStart int64) []Word {
	matches := wordRegex.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return nil
	}
	var words []Word
	// текст перед первым тегом — если есть, ставим на lineStart
	prefix := strings.TrimSpace(text[:matches[0][0]])
	if prefix != "" {
		for _, w := range strings.Fields(prefix) {
			words = append(words, Word{Text: w, Time: lineStart})
		}
	}
	for i, m := range matches {
		parts := make([]string, 4)
		parts[1] = text[m[2]:m[3]]
		parts[2] = text[m[4]:m[5]]
		parts[3] = text[m[6]:m[7]]
		t := parseWordTs(parts)
		// содержимое после тега до следующего тега
		end := len(text)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		chunk := strings.TrimSpace(text[m[1]:end])
		if chunk != "" {
			ws := strings.Fields(chunk)
			for j, w := range ws {
				// первому слову чанка — точное время тега, остальным — +step
				wt := t
				if j > 0 {
					wt = t + int64(j*80)
				}
				words = append(words, Word{Text: w, Time: wt})
			}
		}
	}
	return words
}

func parseLRC(src string) (*Lyrics, error) {
	type rawLine struct {
		start int64
		text  string
	}

	var rawLines []rawLine

	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		m := multiLineRegex.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		// может быть несколько таймкодов подряд — дублируем строку для каждого
		tsMatches := singleTsRegex.FindAllStringSubmatch(m[1], -1)
		text := strings.TrimSpace(m[2])
		for _, tm := range tsMatches {
			start := parseSingleTs(tm)
			rawLines = append(rawLines, rawLine{start: start, text: text})
		}
	}

	sort.SliceStable(rawLines, func(i, j int) bool { return rawLines[i].start < rawLines[j].start })

	var lines []Line
	for i, rl := range rawLines {
		if rl.text == "" {
			// пустая строка-пауза — пропускаем, но она «занимает» таймслот
			continue
		}

		var nextStart int64
		if i+1 < len(rawLines) {
			nextStart = rawLines[i+1].start
		} else {
			nextStart = rl.start + 5000
		}
		if nextStart <= rl.start {
			nextStart = rl.start + 5000
		}
		maxEnd := nextStart - endBufferMs
		if maxEnd <= rl.start {
			maxEnd = nextStart
		}

		// отделяем бэк-вокал
		mainText, backText, hasBack := splitBacking(rl.text)

		// Если основного текста нет, а есть только скобки — всё в бэк
		if mainText == "" && hasBack {
			var backWords []Word
			// есть ли теги в исходной строке?
			backWords = parseWordsWithTags(rl.text, rl.start)
			if backWords == nil {
				backWords = distributeWords(backText, rl.start, maxEnd, 280)
			}
			lines = append(lines, Line{
				Start:     rl.start,
				Words:     nil,
				BackWords: backWords,
				Text:      "",
				BackText:  backText,
			})
			continue
		}

		// главная строка: теги в её части или равномерное распределение
		var mainWords []Word
		mainWords = parseWordsWithTags(mainText, rl.start)
		if mainWords == nil {
			// фиксируем длительность по 320 мс/слово, но не выходим за maxEnd
			mainWords = distributeWords(mainText, rl.start, maxEnd, 320)
		}

		var backWords []Word
		if hasBack {
			backWords = parseWordsWithTags(backText, rl.start)
			if backWords == nil {
				// бэк начинается после окончания основных слов (последнее слово + 60 мс),
				// но не позже, чем maxEnd - 280*len(back)
				var backStart int64
				if len(mainWords) > 0 {
					backStart = mainWords[len(mainWords)-1].Time + 60
				} else {
					backStart = rl.start
				}
				if backStart > maxEnd {
					backStart = maxEnd
				}
				backWords = distributeWords(backText, backStart, maxEnd, 280)
			}
		}

		lines = append(lines, Line{
			Start:     rl.start,
			Words:     mainWords,
			BackWords: backWords,
			Text:      mainText,
			BackText:  backText,
		})
	}

	return &Lyrics{Lines: lines}, nil
}

func (l *Lyrics) GetLineAt(posMs int64) *Line {
	var result *Line
	for i := range l.Lines {
		if l.Lines[i].Start <= posMs {
			result = &l.Lines[i]
		} else {
			break
		}
	}
	return result
}

func (l *Lyrics) NextLineStart(idx int) int64 {
	if idx+1 < len(l.Lines) {
		return l.Lines[idx+1].Start
	}
	return -1
}

func (l *Line) VisibleWords(posMs int64) string {
	var visible []string
	for _, w := range l.Words {
		if w.Time <= posMs {
			visible = append(visible, w.Text)
		}
	}
	return strings.Join(visible, " ")
}

func (l *Line) VisibleBackWords(posMs int64) string {
	var visible []string
	for _, w := range l.BackWords {
		if w.Time <= posMs {
			visible = append(visible, w.Text)
		}
	}
	return strings.Join(visible, " ")
}

var _ = io.Discard
