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
	"unicode"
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

type Line struct {
	Start     int64
	Words     []Word
	BackWords []Word
	Text      string
	BackText  string
	// BackLastEnd — время последнего слова бэк-вокала (мс).
	// Используется в TUI, чтобы дать бэку независимое время жизни.
	BackLastEnd int64
}

type Lyrics struct {
	Lines []Line
}

const endBufferMs = 350

var cacheDir = func() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "acacia")
}()

var multiLineRegex = regexp.MustCompile(`^((?:\[\d{2}:\d{2}\.\d{2,3}\])+)(.*)$`)
var singleTsRegex = regexp.MustCompile(`\[(\d{2}):(\d{2})\.(\d{2,3})\]`)
var wordRegex = regexp.MustCompile(`<(\d{2}):(\d{2})\.(\d{2,3})>([^<]*)`)
var parenRegex = regexp.MustCompile(`\([^)]*\)`)

func cleanTrackName(title string) string {
	title = regexp.MustCompile(`\s*\([^)]*\)`).ReplaceAllString(title, "")
	title = regexp.MustCompile(`\s*\[[^\]]*\]`).ReplaceAllString(title, "")
	title = regexp.MustCompile(`\s+-\s+.*$`).ReplaceAllString(title, "")
	return strings.TrimSpace(title)
}

func hasWordTags(s string) bool {
	return wordRegex.MatchString(s)
}

func fetchLyrics(artist, title string) (*Lyrics, error) {
	cacheFile := filepath.Join(cacheDir, sanitizeFilename(artist)+" - "+sanitizeFilename(title)+".json")
	if data, err := os.ReadFile(cacheFile); err == nil {
		var l Lyrics
		if err := json.Unmarshal(data, &l); err == nil {
			return &l, nil
		}
	}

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

	// Приоритет: первый результат с пословными тегами, иначе — первый синхронизированный.
	var best string
	for _, r := range results {
		if r.SyncedLyrics == "" {
			continue
		}
		if hasWordTags(r.SyncedLyrics) {
			best = r.SyncedLyrics
			break
		}
		if best == "" {
			best = r.SyncedLyrics
		}
	}
	if best == "" {
		return nil, fmt.Errorf("no synced lyrics for %q / %q", artist, title)
	}
	ly, err := parseLRC(best)
	if err != nil {
		return nil, err
	}
	saveCache(cacheFile, ly)
	return ly, nil
}

func saveCache(path string, ly *Lyrics) {
	os.MkdirAll(cacheDir, 0755)
	data, _ := json.Marshal(ly)
	os.WriteFile(path, data, 0644)
}

func sanitizeFilename(s string) string {
	return regexp.MustCompile(`[^\w\-_. ]`).ReplaceAllString(s, "_")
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

func splitBacking(s string) (string, string, bool) {
	var backs []string
	main := parenRegex.ReplaceAllStringFunc(s, func(m string) string {
		inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(m, "("), ")"))
		if inner != "" {
			backs = append(backs, inner)
		}
		return ""
	})
	main = strings.Join(strings.Fields(main), " ")
	back := strings.Join(backs, " ")
	return main, back, back != ""
}

// syllableCount — грубая оценка количества слогов: гласные латиницы и кириллицы.
func syllableCount(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			lr := unicode.ToLower(r)
			switch lr {
			case 'a', 'e', 'i', 'o', 'u', 'y',
				'а', 'е', 'ё', 'и', 'о', 'у', 'ы', 'э', 'ю', 'я':
				n++
			}
		}
	}
	if n == 0 {
		// слово без гласных (напр. "ммм") — считаем как 1 слог
		n = utf8.RuneCountInString(s)
		if n == 0 {
			n = 1
		}
	}
	return n
}

// endsWithPause — если слово заканчивается на пунктуацию, добавляем микропаузу.
func endsWithPause(w string) bool {
	w = strings.TrimSpace(w)
	if w == "" {
		return false
	}
	last, _ := utf8.DecodeLastRuneInString(w)
	switch last {
	case ',', '.', '—', '–', '-', '!', '?', ';', ':':
		return true
	}
	return false
}

const breatheMs = 180

// distributeWords распределяет слова между start и maxEnd.
// Использует слоги + микропаузы после пунктуации.
func distributeWords(text string, start, maxEnd int64, msPerSyllable int64) []Word {
	wordList := strings.Fields(text)
	if len(wordList) == 0 {
		return nil
	}
	if maxEnd <= start {
		maxEnd = start + 1
	}
	realDuration := maxEnd - start

	// «вес» каждого слова в мс: слоги * msPerSyllable + возможная пауза
	weights := make([]int64, len(wordList))
	var total int64
	for i, w := range wordList {
		wt := int64(syllableCount(w)) * msPerSyllable
		if endsWithPause(w) {
			wt += breatheMs
		}
		weights[i] = wt
		total += wt
	}
	if total <= 0 {
		total = 1
	}

	// Ограничиваем общую длительность произнесения до реального окна
	speakDuration := total
	if speakDuration > realDuration {
		// масштабируем пропорционально
		for i := range weights {
			weights[i] = weights[i] * realDuration / total
			if weights[i] < 1 {
				weights[i] = 1
			}
		}
		speakDuration = realDuration
	}
	if speakDuration < 120 {
		speakDuration = 120
	}

	words := make([]Word, 0, len(wordList))
	cursor := start
	words = append(words, Word{Text: wordList[0], Time: cursor})
	cursor += weights[0]
	for i := 1; i < len(wordList); i++ {
		t := cursor
		if t > maxEnd {
			t = maxEnd
		}
		words = append(words, Word{Text: wordList[i], Time: t})
		cursor += weights[i]
	}
	return words
}

func parseWordsWithTags(text string, lineStart int64) []Word {
	matches := wordRegex.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return nil
	}
	var words []Word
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
		t := parseSingleTs(parts)
		end := len(text)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		chunk := strings.TrimSpace(text[m[1]:end])
		if chunk != "" {
			for j, w := range strings.Fields(chunk) {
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
		tsMatches := singleTsRegex.FindAllStringSubmatch(m[1], -1)
		text := strings.TrimSpace(m[2])
		for _, tm := range tsMatches {
			rawLines = append(rawLines, rawLine{parseSingleTs(tm), text})
		}
	}
	sort.SliceStable(rawLines, func(i, j int) bool { return rawLines[i].start < rawLines[j].start })

	var lines []Line
	for i, rl := range rawLines {
		if rl.text == "" {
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

		mainText, backText, hasBack := splitBacking(rl.text)

		// только скобки — вся строка уходит в бэк
		if mainText == "" && hasBack {
			var backWords []Word
			backWords = parseWordsWithTags(rl.text, rl.start)
			if backWords == nil {
				backWords = distributeWords(backText, rl.start, maxEnd, 280)
			}
			var lastEnd int64
			if len(backWords) > 0 {
				lastEnd = backWords[len(backWords)-1].Time
			}
			lines = append(lines, Line{
				Start:       rl.start,
				BackWords:   backWords,
				BackText:    backText,
				BackLastEnd: lastEnd,
			})
			continue
		}

		var mainWords []Word = parseWordsWithTags(mainText, rl.start)
		if mainWords == nil {
			// 320 мс на слог — естественнее, чем на слово
			mainWords = distributeWords(mainText, rl.start, maxEnd, 320)
		}

		var backWords []Word
		var backLastEnd int64
		if hasBack {
			backWords = parseWordsWithTags(backText, rl.start)
			if backWords == nil {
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
			if len(backWords) > 0 {
				backLastEnd = backWords[len(backWords)-1].Time
			}
		}

		lines = append(lines, Line{
			Start:       rl.start,
			Words:       mainWords,
			BackWords:   backWords,
			Text:        mainText,
			BackText:    backText,
			BackLastEnd: backLastEnd,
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

func (l *Line) VisibleWords(posMs int64) string {
	var visible []string
	for _, w := range l.Words {
		if w.Time <= posMs {
			visible = append(visible, w.Text)
		}
	}
	return strings.Join(visible, " ")
}

// VisibleBackWords — аналогично, но для бэка. Параметр posMs — момент,
// когда бэк ещё «жив» (TUI может передать позицию с учётом backEndsAt).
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
