package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	maxPlaylistItems = 200
	searchResults    = 20
	maxQueryLength   = 200
)

// Markers that make our own yt-dlp output lines unambiguous.
const (
	markMeta     = "@@META@@"
	markStreams  = "@@STREAMS@@"
	markProgress = "@@PROGRESS@@"
	markPost     = "@@POST@@"
	markFile     = "@@FILE@@"
)

var (
	formats   = []string{"mp4", "mp3", "m4a", "opus"}
	qualities = []string{"best", "2160", "1440", "1080", "720", "480", "360"}
)

type YtDlp struct {
	cfg Config
}

type Info struct {
	Type      string  `json:"type"` // video | playlist | search
	URL       string  `json:"url"`
	Title     string  `json:"title"`
	Uploader  string  `json:"uploader"`
	Thumbnail string  `json:"thumbnail"`
	Duration  float64 `json:"duration"`
	MaxHeight int     `json:"maxHeight"`
	Entries   []Info  `json:"entries,omitempty"`
	Truncated bool    `json:"truncated,omitempty"`
}

type rawInfo struct {
	Type       string  `json:"_type"`
	Title      string  `json:"title"`
	Uploader   string  `json:"uploader"`
	Channel    string  `json:"channel"`
	URL        string  `json:"url"`
	WebpageURL string  `json:"webpage_url"`
	Thumbnail  string  `json:"thumbnail"`
	Duration   float64 `json:"duration"`
	Artist     string  `json:"artist"`
	Track      string  `json:"track"`
	Album      string  `json:"album"`
	Year       int     `json:"release_year"`
	Thumbnails []struct {
		URL string `json:"url"`
	} `json:"thumbnails"`
	Formats []struct {
		VCodec string `json:"vcodec"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
	} `json:"formats"`
	PlaylistCount int        `json:"playlist_count"`
	Entries       []*rawInfo `json:"entries"`
}

func (r *rawInfo) toInfo() Info {
	i := Info{Type: "video", URL: r.WebpageURL, Title: r.Title, Uploader: r.Uploader, Thumbnail: r.Thumbnail, Duration: r.Duration}
	if i.URL == "" {
		i.URL = r.URL
	}
	if i.Uploader == "" {
		i.Uploader = r.Channel
	}
	if i.Thumbnail == "" && len(r.Thumbnails) > 0 {
		i.Thumbnail = r.Thumbnails[len(r.Thumbnails)-1].URL
	}
	for _, f := range r.Formats {
		// yt-dlp defines resolution by the smaller side, so vertical videos work too.
		if f.VCodec != "none" {
			i.MaxHeight = max(i.MaxHeight, min(f.Width, f.Height))
		}
	}
	return i
}

// flatten resolves nested playlists (channel tabs) into a flat list of videos.
func (r *rawInfo) flatten(out []Info) []Info {
	for _, e := range r.Entries {
		switch {
		case e == nil:
		case e.Type == "playlist":
			out = e.flatten(out)
		default:
			out = append(out, e.toInfo())
		}
	}
	return out
}

func parseInfo(data []byte) (Info, error) {
	var raw rawInfo
	if err := json.Unmarshal(data, &raw); err != nil {
		return Info{}, fmt.Errorf("parse yt-dlp output: %w", err)
	}
	info := raw.toInfo()
	if raw.Type == "playlist" {
		info.Type = "playlist"
		info.Entries = raw.flatten(nil)
		info.Truncated = raw.PlaylistCount > maxPlaylistItems || len(info.Entries) > maxPlaylistItems
		info.Entries = info.Entries[:min(len(info.Entries), maxPlaylistItems)]
	}
	return info, nil
}

// validateURL restricts targets to the configured hosts, so the server cannot
// be used to probe the internal network.
func (y *YtDlp) validateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return errors.New("ungültige URL")
	}
	host := strings.ToLower(u.Hostname())
	for _, a := range y.cfg.AllowedHosts {
		if a == "*" || host == a || strings.HasSuffix(host, "."+a) {
			return nil
		}
	}
	return fmt.Errorf("Host %q ist nicht erlaubt", host)
}

// command runs yt-dlp in its own process group so that cancelling also stops ffmpeg.
func (y *YtDlp) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, y.cfg.YtDlp, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

// baseArgs prepares a working directory with a private copy of cookies.txt,
// because yt-dlp writes the cookie file back when it exits.
func (y *YtDlp) baseArgs(workDir string) ([]string, error) {
	args := []string{"--ignore-config", "--no-playlist", "--no-colors", "--socket-timeout", "30"}
	data, err := os.ReadFile(filepath.Join(y.cfg.ConfigDir, "cookies.txt"))
	if errors.Is(err, os.ErrNotExist) {
		return args, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read cookies.txt: %w", err)
	}
	p := filepath.Join(workDir, "cookies.txt")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		return nil, err
	}
	return append(args, "--cookies", p), nil
}

func (y *YtDlp) Info(ctx context.Context, rawURL string) (Info, error) {
	dir, err := os.MkdirTemp(y.cfg.TempDir, "info-")
	if err != nil {
		return Info{}, err
	}
	defer os.RemoveAll(dir)
	args, err := y.baseArgs(dir)
	if err != nil {
		return Info{}, err
	}
	args = append(args, "-J", "--flat-playlist", "--playlist-end", strconv.Itoa(maxPlaylistItems), "--", rawURL)
	cmd := y.command(ctx, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return Info{}, errors.New("Zeitüberschreitung beim Abrufen der Informationen")
		}
		return Info{}, ytdlpError(stderr.String(), err)
	}
	return parseInfo(stdout.Bytes())
}

// Preview streams the audio of a video as MP3. start is called once the
// first data has arrived; an error before that means nothing was sent.
//
// YouTube's own audio is fragmented MP4 or WebM, which Safari does not play
// from a stream that cannot seek. MP3 plays everywhere, so ffmpeg converts.
func (y *YtDlp) Preview(ctx context.Context, rawURL string, start func(contentType string) io.Writer) error {
	dir, err := os.MkdirTemp(y.cfg.TempDir, "preview-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	args, err := y.baseArgs(dir)
	if err != nil {
		return err
	}
	// The rate limit is a few times real time, so that a preview nobody
	// listens to does not pull the whole file at full speed.
	args = append(args, "--quiet", "--no-warnings", "--limit-rate", "96K", "-f", "ba[ext=m4a]/ba/b", "-o", "-", "--", rawURL)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	var ytErr, ffErr bytes.Buffer
	yt := y.command(ctx, args...)
	yt.Stdout, yt.Stderr = pw, &ytErr
	ff := exec.CommandContext(ctx, y.cfg.FFmpeg, "-hide_banner", "-loglevel", "error",
		// Start after a little input; the default waits for seconds of it.
		"-probesize", "64k", "-analyzeduration", "0", "-i", "pipe:0",
		"-vn", "-c:a", "libmp3lame", "-b:a", "128k", "-f", "mp3", "pipe:1")
	ff.Stdin, ff.Stderr = pr, &ffErr
	stdout, err := ff.StdoutPipe()
	if err == nil {
		err = yt.Start()
	}
	if err == nil {
		if err = ff.Start(); err != nil {
			cancel()
			yt.Wait()
		}
	}
	// The children have their own ends; ours would keep the pipe open.
	pr.Close()
	pw.Close()
	if err != nil {
		return err
	}

	head := make([]byte, 512)
	n, _ := io.ReadFull(stdout, head)
	if n > 0 {
		out := start("audio/mpeg")
		if _, err := out.Write(head[:n]); err == nil {
			io.Copy(out, stdout)
		}
	}
	cancel() // the listener stopped or the stream is complete
	ffWait, ytWait := ff.Wait(), yt.Wait()
	if n > 0 {
		return nil
	}
	if ytErr.Len() > 0 || ffErr.Len() == 0 {
		return ytdlpError(ytErr.String(), cmp.Or(ytWait, errors.New("keine Daten")))
	}
	return fmt.Errorf("ffmpeg: %s (%w)", strings.TrimSpace(ffErr.String()), cmp.Or(ffWait, errors.New("keine Daten")))
}

// Search looks for videos on YouTube. The query cannot be taken for an option
// or another extractor, because it follows "--" and the "ytsearch" prefix.
func (y *YtDlp) Search(ctx context.Context, query string) (Info, error) {
	info, err := y.Info(ctx, fmt.Sprintf("ytsearch%d:%s", searchResults, query))
	if err != nil {
		return Info{}, err
	}
	info.Type, info.Title, info.URL, info.Truncated = "search", query, "", false
	// The search also finds channels and playlists; only videos can be queued.
	info.Entries = slices.DeleteFunc(info.Entries, func(e Info) bool {
		return !strings.Contains(e.URL, "/watch?") && !strings.Contains(e.URL, "/shorts/")
	})
	return info, nil
}

func ytdlpError(stderr string, err error) error {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	for _, l := range slices.Backward(lines) {
		if msg, ok := strings.CutPrefix(l, "ERROR: "); ok {
			return errors.New(msg)
		}
	}
	return fmt.Errorf("yt-dlp: %w", err)
}

type Event struct {
	Title, Thumbnail, Uploader string
	Tags                       Tags // music metadata supplied by YouTube
	Duration                   float64
	Progress                   float64 // 0-100 across all streams
	Speed                      float64
	ETA                        int
	File                       string
	Kind                       string // meta | progress | processing | file
}

func downloadArgs(format, quality, downloadDir, workDir string) []string {
	args := []string{
		"--newline", "--progress", "--no-simulate",
		"--print", "before_dl:" + markMeta + "%(.{title,thumbnail,uploader,duration,artist,track,album,release_year})j",
		"--print", "before_dl:" + markStreams + "%(requested_formats.:.format_id)j",
		"--print", "after_move:" + markFile + "%(filepath)s",
		"--progress-template", "download:" + markProgress + "%(progress.status)s|%(progress.downloaded_bytes)s|%(progress.total_bytes)s|%(progress.total_bytes_estimate)s|%(progress.speed)s|%(progress.eta)s",
		"--progress-template", "postprocess:" + markPost + "%(progress.status)s",
		"-P", downloadDir, "-P", "temp:" + workDir,
		"--embed-metadata", "--no-mtime",
	}
	if format == "mp4" {
		res := "res"
		if quality != "best" {
			res = "res:" + quality
		}
		return append(args,
			"-f", "bv*+ba/b", "-S", res+",vcodec:h264,acodec:aac",
			"--merge-output-format", "mp4", "--remux-video", "mp4",
			"-o", "%(title).150B [%(id)s] [%(resolution)s].%(ext)s")
	}
	return append(args,
		"-f", "ba/b", "-x", "--audio-format", format, "--audio-quality", "0", "--embed-thumbnail",
		"-o", "%(title).150B [%(id)s].%(ext)s")
}

// Download blocks until yt-dlp exits. emit is called serially.
func (y *YtDlp) Download(ctx context.Context, id, rawURL, format, quality string, emit func(Event)) error {
	workDir := filepath.Join(y.cfg.TempDir, id)
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return err
	}
	// Keep partial files on shutdown so the restarted job can resume.
	defer func() {
		if !errors.Is(context.Cause(ctx), errShutdown) {
			os.RemoveAll(workDir)
		}
	}()
	downloadDir, err := filepath.Abs(y.cfg.DownloadDir)
	if err != nil {
		return err
	}
	absWork, err := filepath.Abs(workDir)
	if err != nil {
		return err
	}
	args, err := y.baseArgs(absWork)
	if err != nil {
		return err
	}
	args = append(args, downloadArgs(format, quality, downloadDir, absWork)...)
	cmd := y.command(ctx, append(args, "--", rawURL)...)

	pr, pw := io.Pipe()
	// The same writer for both streams makes os/exec use a single pipe.
	cmd.Stdout, cmd.Stderr = pw, pw
	p := &outputParser{streams: 1, emit: emit}
	var wg sync.WaitGroup
	wg.Go(func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(nil, 4<<20)
		for sc.Scan() {
			p.line(sc.Text())
		}
		io.Copy(io.Discard, pr) // never block yt-dlp, even after a scan error
	})
	err = cmd.Run()
	pw.Close()
	wg.Wait()
	switch {
	case ctx.Err() != nil:
		return context.Cause(ctx)
	case err != nil:
		return ytdlpError(p.errLine, err)
	case !p.gotFile:
		return errors.New("yt-dlp hat keine Datei erzeugt")
	}
	return nil
}

type outputParser struct {
	streams, done int
	gotFile       bool
	errLine       string
	emit          func(Event)
}

func (p *outputParser) line(l string) {
	l = strings.TrimSpace(l)
	if s, ok := strings.CutPrefix(l, markMeta); ok {
		var r rawInfo
		if json.Unmarshal([]byte(s), &r) == nil {
			t := Tags{Title: r.Track, Artist: r.Artist, Album: r.Album}
			if r.Year > 0 {
				t.Year = strconv.Itoa(r.Year)
			}
			p.emit(Event{Kind: "meta", Title: r.Title, Thumbnail: r.Thumbnail, Uploader: r.Uploader, Duration: r.Duration, Tags: t})
		}
	} else if s, ok := strings.CutPrefix(l, markStreams); ok {
		var ids []string
		if json.Unmarshal([]byte(s), &ids) == nil && len(ids) > 0 {
			p.streams = len(ids)
		}
	} else if s, ok := strings.CutPrefix(l, markProgress); ok {
		p.progress(strings.Split(s, "|"))
	} else if strings.HasPrefix(l, markPost) {
		p.emit(Event{Kind: "processing"})
	} else if s, ok := strings.CutPrefix(l, markFile); ok {
		p.gotFile = true
		p.emit(Event{Kind: "file", File: s})
	} else if strings.HasPrefix(l, "ERROR: ") {
		p.errLine = l
	}
}

func (p *outputParser) progress(f []string) {
	if len(f) != 6 {
		return
	}
	num := func(i int) float64 { v, _ := strconv.ParseFloat(f[i], 64); return v }
	total := num(2)
	if total == 0 {
		total = num(3)
	}
	var frac float64
	if total > 0 {
		frac = min(num(1)/total, 1)
	}
	if f[0] == "finished" {
		frac = 1
	}
	// The first stream is the video and makes up nearly all of the size.
	start, weight := 0.0, 1.0
	if p.streams > 1 {
		weight = 0.9
		if p.done > 0 {
			rest := 0.1 / float64(p.streams-1)
			start, weight = min(0.9+rest*float64(p.done-1), 1-rest), rest
		}
	}
	p.emit(Event{Kind: "progress", Progress: (start + weight*frac) * 100, Speed: num(4), ETA: int(num(5))})
	if f[0] == "finished" {
		p.done++
	}
}
