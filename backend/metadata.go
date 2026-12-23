package main

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

//go:embed tag.py
var tagScript string

const (
	userAgent = "yt-downloader/1.0"
	// Allowed difference between the YouTube video and the recording.
	maxDurationDiff = 15.0
	// MusicBrainz often sheds load with a 503 that is gone seconds later.
	maxAttempts = 8
)

// Tags are the editable metadata of an audio file. Empty means "not set".
type Tags struct {
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	Album       string `json:"album"`
	AlbumArtist string `json:"albumArtist"`
	Year        string `json:"year"`
	Track       string `json:"track"`
	Genre       string `json:"genre"`
	// CoverID is a MusicBrainz release group. Empty keeps the embedded cover.
	CoverID string `json:"coverId,omitempty"`
}

type Candidate struct {
	Tags
	Duration float64 `json:"duration"`
	rank     int
}

var (
	reDigits = regexp.MustCompile(`^\d{0,4}$`)
	reUUID   = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	reNoise  = regexp.MustCompile(`(?i)\s*[(\[{][^)\]}]*\b(official|offizielles?|video|videoclip|audio|lyrics?|visuali[sz]er|hd|hq|4k|uhd|m/?v|remaster(ed)?|explicit|copyright)\b[^)\]}]*[)\]}]`)
	reFeat   = regexp.MustCompile(`(?i)\s*[(\[]?\b(feat\.?|ft\.|featuring)\s.*$`)
	reDash   = regexp.MustCompile(`\s+[-–—]\s+`)
)

func (t Tags) validate() error {
	if strings.TrimSpace(t.Title) == "" {
		return errors.New("der Titel darf nicht leer sein")
	}
	if !reDigits.MatchString(t.Year) || !reDigits.MatchString(t.Track) {
		return errors.New("Jahr und Titelnummer müssen Zahlen sein")
	}
	if t.CoverID != "" && !reUUID.MatchString(t.CoverID) {
		return errors.New("ungültiges Cover")
	}
	return nil
}

// guessTags derives title and artist from typical YouTube names such as
// "Artist - Title (Official Video)" or the auto-generated "Artist - Topic" channels.
func guessTags(title, uploader string) Tags {
	title = strings.TrimSpace(reNoise.ReplaceAllString(title, ""))
	if p := reDash.Split(title, 2); len(p) == 2 && p[0] != "" && p[1] != "" {
		return Tags{Artist: strings.TrimSpace(p[0]), Title: strings.Trim(p[1], ` "“”„`)}
	}
	artist := strings.TrimSuffix(strings.TrimSuffix(uploader, " - Topic"), "VEVO")
	return Tags{Title: title, Artist: strings.TrimSpace(artist)}
}

// errCover means that nothing was written because the cover is unavailable.
var errCover = errors.New("Cover konnte nicht geladen werden")

type Metadata struct {
	MusicBrainz string
	CoverArt    string
	Python      string
	client      *http.Client
	interval    time.Duration // between MusicBrainz calls

	mu   sync.Mutex // serializes MusicBrainz calls
	last time.Time
}

func NewMetadata(python string) *Metadata {
	return &Metadata{
		MusicBrainz: "https://musicbrainz.org", CoverArt: "https://coverartarchive.org",
		Python: python, client: &http.Client{Timeout: 20 * time.Second},
		interval: 1100 * time.Millisecond, // the API allows one call per second
	}
}

type mbCredits []struct {
	Name       string `json:"name"`
	JoinPhrase string `json:"joinphrase"`
}

func (c mbCredits) String() string {
	var b strings.Builder
	for _, a := range c {
		b.WriteString(a.Name + a.JoinPhrase)
	}
	return b.String()
}

type mbRelease struct {
	Title   string    `json:"title"`
	Status  string    `json:"status"`
	Date    string    `json:"date"`
	Credits mbCredits `json:"artist-credit"`
	Group   struct {
		ID        string   `json:"id"`
		Primary   string   `json:"primary-type"`
		Secondary []string `json:"secondary-types"`
	} `json:"release-group"`
	Media []struct {
		Offset int `json:"track-offset"`
	} `json:"media"`
}

// rank prefers the original studio album over singles, compilations and bootlegs.
func (r mbRelease) rank() int {
	n := 0
	if r.Status != "Official" {
		n += 4
	}
	if len(r.Group.Secondary) > 0 {
		n += 2
	}
	if r.Group.Primary != "Album" {
		n++
	}
	return n
}

type mbRecording struct {
	Title    string      `json:"title"`
	Length   float64     `json:"length"`
	First    string      `json:"first-release-date"`
	Credits  mbCredits   `json:"artist-credit"`
	Releases []mbRelease `json:"releases"`
	Tags     []struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	} `json:"tags"`
}

func (r mbRecording) candidate() Candidate {
	c := Candidate{Duration: r.Length / 1000, rank: 8}
	c.Title, c.Artist, c.Year = r.Title, r.Credits.String(), year(r.First)
	if len(r.Releases) > 0 {
		best := slices.MinFunc(r.Releases, func(a, b mbRelease) int {
			return cmp.Or(cmp.Compare(a.rank(), b.rank()), cmp.Compare(cmp.Or(a.Date, "9999"), cmp.Or(b.Date, "9999")))
		})
		c.rank = best.rank()
		c.Album, c.CoverID = best.Title, best.Group.ID
		c.AlbumArtist = cmp.Or(best.Credits.String(), c.Artist)
		c.Year = cmp.Or(year(best.Date), c.Year)
		if len(best.Media) > 0 {
			c.Track = strconv.Itoa(best.Media[0].Offset + 1)
		}
	}
	top := 0
	for _, t := range r.Tags {
		if t.Count > top {
			top, c.Genre = t.Count, t.Name
		}
	}
	return c
}

func year(date string) string {
	if len(date) >= 4 {
		return date[:4]
	}
	return ""
}

// Search returns candidates, best first. duration > 0 restricts the length.
func (m *Metadata) Search(ctx context.Context, title, artist string, duration float64) ([]Candidate, error) {
	title = strings.TrimSpace(reFeat.ReplaceAllString(title, ""))
	artist = strings.TrimSpace(reFeat.ReplaceAllString(artist, ""))
	if title == "" {
		return nil, errors.New("der Titel darf nicht leer sein")
	}
	q := "recording:" + quote(title)
	if artist != "" {
		q += " AND artist:" + quote(artist)
	}
	if duration > 0 {
		q += fmt.Sprintf(" AND dur:[%d TO %d]", int(max(duration-maxDurationDiff, 0)*1000), int((duration+maxDurationDiff)*1000))
	}
	var res struct {
		Recordings []mbRecording `json:"recordings"`
	}
	if err := m.query(ctx, q, &res); err != nil {
		return nil, err
	}
	out := make([]Candidate, 0, len(res.Recordings))
	for _, r := range res.Recordings {
		out = append(out, r.candidate())
	}
	exact := func(c Candidate) int {
		if normalize(c.Title) == normalize(title) {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(out, func(a, b Candidate) int {
		return cmp.Or(cmp.Compare(exact(a), exact(b)), cmp.Compare(a.rank, b.rank), cmp.Compare(cmp.Or(a.Year, "9999"), cmp.Or(b.Year, "9999")))
	})
	// Many recordings lead to the same album; list each only once.
	seen := map[string]bool{}
	return slices.DeleteFunc(out, func(c Candidate) bool {
		k := normalize(c.Title + "|" + c.Artist + "|" + c.Album)
		dup := seen[k]
		seen[k] = true
		return dup
	}), nil
}

// Match returns metadata only when title, artist and length all agree. It also
// tries both names swapped, for videos called "Title - Artist".
func (m *Metadata) Match(ctx context.Context, title, artist string, duration float64) (Tags, bool, error) {
	t, ok, err := m.match(ctx, title, artist, duration)
	if err == nil && !ok {
		return m.match(ctx, artist, title, duration)
	}
	return t, ok, err
}

func (m *Metadata) match(ctx context.Context, title, artist string, duration float64) (Tags, bool, error) {
	if artist == "" || duration <= 0 {
		return Tags{}, false, nil
	}
	list, err := m.Search(ctx, title, artist, duration)
	if err != nil {
		return Tags{}, false, err
	}
	wantTitle, wantArtist := normalize(reFeat.ReplaceAllString(title, "")), normalize(reFeat.ReplaceAllString(artist, ""))
	for _, c := range list {
		gotArtist := normalize(c.Artist)
		if wantTitle != "" && normalize(reFeat.ReplaceAllString(c.Title, "")) == wantTitle &&
			wantArtist != "" && (gotArtist == wantArtist || strings.Contains(" "+gotArtist+" ", " "+wantArtist+" ")) {
			return c.Tags, true, nil
		}
	}
	return Tags{}, false, nil
}

// normalize ignores case and punctuation when comparing names.
func normalize(s string) string {
	s = strings.NewReplacer("'", "", "’", "", "&", " and ").Replace(strings.ToLower(s))
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }), " ")
}

// quote builds a Lucene phrase.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func (m *Metadata) query(ctx context.Context, q string, v any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u := m.MusicBrainz + "/ws/2/recording?" + url.Values{"query": {q}, "fmt": {"json"}, "limit": {"100"}}.Encode()
	for attempt := 0; ; attempt++ {
		select {
		case <-time.After(time.Until(m.last.Add(m.interval))):
		case <-ctx.Done():
			return ctx.Err()
		}
		res, err := m.get(ctx, u)
		m.last = time.Now()
		if err != nil {
			return fmt.Errorf("MusicBrainz ist nicht erreichbar: %w", err)
		}
		if res.StatusCode == http.StatusServiceUnavailable && attempt < maxAttempts-1 {
			res.Body.Close()
			m.last = m.last.Add(m.interval) // back off to half the usual rate
			continue
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("MusicBrainz antwortet mit %s", res.Status)
		}
		return json.NewDecoder(io.LimitReader(res.Body, 20<<20)).Decode(v)
	}
}

func (m *Metadata) get(ctx context.Context, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	return m.client.Do(req)
}

// cover returns nil if the archive has no usable picture.
func (m *Metadata) cover(ctx context.Context, id string) ([]byte, error) {
	res, err := m.get(ctx, m.CoverArt+"/release-group/"+id+"/front-500")
	if err != nil {
		return nil, fmt.Errorf("Cover Art Archive: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Cover Art Archive: %s", res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 10<<20))
	if err != nil {
		return nil, fmt.Errorf("Cover Art Archive: %w", err)
	}
	if ct := http.DetectContentType(data); ct != "image/jpeg" && ct != "image/png" {
		return nil, nil
	}
	return data, nil
}

// Write tags a copy and then replaces the file, so a failure cannot damage it.
func (m *Metadata) Write(ctx context.Context, path string, t Tags) error {
	var cover []byte
	if t.CoverID != "" {
		var err error
		for range 3 {
			if cover, err = m.cover(ctx, t.CoverID); err == nil || ctx.Err() != nil {
				break
			}
			time.Sleep(m.interval)
		}
		if err != nil {
			return fmt.Errorf("%w: %w", errCover, err)
		}
	}
	tmp, err := copyToTemp(path)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	in, err := json.Marshal(map[string]any{
		"path":  tmp,
		"cover": cover, // []byte is encoded as base64
		"tags": map[string]string{
			"title": t.Title, "artist": t.Artist, "album": t.Album, "albumartist": t.AlbumArtist,
			"date": t.Year, "tracknumber": t.Track, "genre": t.Genre,
		},
	})
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, m.Python, "-I", "-c", tagScript)
	cmd.Stdin = bytes.NewReader(in)
	if out, err := cmd.CombinedOutput(); err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		return fmt.Errorf("Metadaten schreiben: %w: %s", err, lines[len(lines)-1])
	}
	return os.Rename(tmp, path)
}

func copyToTemp(path string) (string, error) {
	src, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil {
		return "", err
	}
	dst, err := os.CreateTemp(filepath.Dir(path), ".tagging-*"+filepath.Ext(path))
	if err != nil {
		return "", err
	}
	_, err = io.Copy(dst, src)
	if err = errors.Join(err, dst.Chmod(st.Mode().Perm()), dst.Close()); err != nil {
		os.Remove(dst.Name())
		return "", err
	}
	return dst.Name(), nil
}
