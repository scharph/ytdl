package main

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
)

// libraryPath is where a tagged audio file belongs below the download
// directory: Artist/Album/Title.ext, the layout media servers expect. It is
// empty when the tags do not say enough.
func libraryPath(t Tags, ext string) string {
	artist, title := pathPart(cmpOr(t.AlbumArtist, t.Artist)), pathPart(t.Title)
	if artist == "" || title == "" {
		return ""
	}
	return path.Join(artist, pathPart(t.Album), title+ext)
}

func cmpOr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// pathPart makes a tag safe as one file or directory name on every common
// file system. Tags come from the internet, so nothing in them may leave the
// download directory.
func pathPart(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, s)
	s = strings.Trim(s, " .") // no hidden files, no "..", nothing Windows rejects
	if r := []rune(s); len(r) > 100 {
		s = strings.TrimRight(string(r[:100]), " .")
	}
	return s
}

// organize moves a job's file to its library path. The caller holds m.mu.
func (m *Manager) organize(j *Job) {
	if m.organized == nil || !m.organized() || j.Tags == nil || j.Filename == "" {
		return
	}
	want := libraryPath(*j.Tags, path.Ext(j.Filename))
	if want == "" || want == j.Filename {
		return
	}
	root, err := os.OpenRoot(m.dir)
	if err != nil {
		slog.Warn("organize", "id", j.ID, "error", err)
		return
	}
	defer root.Close()
	// Never overwrite another download that has the same tags.
	free, ext := want, path.Ext(want)
	for n := 2; ; n++ {
		if _, err := root.Lstat(free); errors.Is(err, fs.ErrNotExist) {
			break
		}
		free = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(want, ext), n, ext)
	}
	if err := root.MkdirAll(path.Dir(free), 0o755); err != nil {
		slog.Warn("organize", "id", j.ID, "error", err)
		return
	}
	if err := root.Rename(j.Filename, free); err != nil {
		slog.Warn("organize", "id", j.ID, "error", err)
		return
	}
	prune(root, j.Filename)
	j.Filename = free
}

// prune removes the directories that a moved or deleted file left empty.
func prune(root *os.Root, file string) {
	for dir := path.Dir(filepath.ToSlash(file)); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if root.Remove(dir) != nil {
			return
		}
	}
}
