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
	Start int64
	Words []Word
	Text  string
}

type Lyrics struct {
	Lines []Line
}

var cacheDir = func() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "acacia")
}()

var lineRegex = regexp.MustCompile(`^\[(\d{2}):(\d{2})\.(\d{2,3})\](.*)$`)
var wordRegex = regexp.MustCompile(`<(\d{2}):(\d{2})\.(\d{2,3})>([^<]*)`)

// cleanTrackName убирает (Remastered), [feat. ...], - Live и т.п.
func cleanTrackName(title string) string {
	// круглые скобки
	reParen := regexp.MustCompile(`\s*\([^)]*\)`)
	title = reParen.ReplaceAllString(title, "")
	// квадратные скобки
	reBracket := regexp.MustCompile(`\s*\[[^\]]*\]`)
	title = reBracket.ReplaceAllString(title, "")
	// дефисные хвосты: " - Live", " - Remastered 2011" и т.п.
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

	// Попытка 1: точный /api/get
	u := fmt.Sprintf("https://lrclib.net/api/get?artist_name=%s&track_name=%s",
		url.QueryEscape(artist), url.QueryEscape(title))
	resp, err := http.Get(u)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == 200 {
			var lr lrclibResponse
			if err := json.NewDecoder(resp.Body).Decode(&lr); err == nil && lr.SyncedLyrics != "" {
				ly, err := parseLRC(lr.SyncedLyrics)
				if err == nil {
					saveCache(cacheFile, ly)
					return ly, nil
				}
			}
		}
	}

	// Попытка 2: поиск с очищенным названием
	cleanTitle := cleanTrackName(title)
	if cleanTitle == "" || cleanTitle == title {
		// даже если не изменилось — всё равно пробуем search по "artist title"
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

	return nil, fmt.Errorf("no synced lyrics found for %q / %q", artist, title)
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

func parseTimestamp(parts []string) int64 {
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

func parseLRC(src string) (*Lyrics, error) {
	var rawLines []struct {
		start int64
		text  string
	}

	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		m := lineRegex.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		start := parseTimestamp(m)
		rawLines = append(rawLines, struct {
			start int64
			text  string
		}{start, strings.TrimSpace(m[4])})
	}

	sort.Slice(rawLines, func(i, j int) bool { return rawLines[i].start < rawLines[j].start })

	var lines []Line
	for i, rl := range rawLines {
		if rl.text == "" {
			continue
		}

		var words []Word
		enhancedMatches := wordRegex.FindAllStringSubmatch(rl.text, -1)
		if len(enhancedMatches) > 0 {
			for _, wm := range enhancedMatches {
				t := parseTimestamp(wm)
				text := strings.TrimSpace(wm[4])
				if text != "" {
					words = append(words, Word{Text: text, Time: t})
				}
			}
		} else {
			var nextStart int64
			if i+1 < len(rawLines) {
				nextStart = rawLines[i+1].start
			} else {
				nextStart = rl.start + 4000
			}
			realDuration := nextStart - rl.start
			if realDuration <= 0 {
				realDuration = 4000
			}

			wordList := strings.Fields(rl.text)
			if len(wordList) == 0 {
				continue
			}

			const msPerWord = 320
			speakDuration := int64(msPerWord * len(wordList))
			if speakDuration > realDuration {
				speakDuration = realDuration
			}
			if speakDuration < 150 {
				speakDuration = 150
			}

			totalChars := 0
			for _, w := range wordList {
				totalChars += len(w)
			}
			if totalChars == 0 {
				totalChars = 1
			}

			words = append(words, Word{Text: wordList[0], Time: rl.start})
			if len(wordList) > 1 {
				elapsedChars := len(wordList[0])
				for _, w := range wordList[1:] {
					elapsedChars += len(w)
					t := rl.start + int64(float64(speakDuration)*float64(elapsedChars)/float64(totalChars))
					words = append(words, Word{Text: w, Time: t})
				}
			}
		}

		if len(words) > 0 {
			lines = append(lines, Line{Start: rl.start, Words: words, Text: rl.text})
		}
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

var _ = io.Discard
