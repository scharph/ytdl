package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeYtDlp behaves like yt-dlp for the arguments this project passes. Its
// behaviour depends on the video ID in the URL.
const fakeYtDlp = `#!/bin/sh
for a in "$@"; do last="$a"; [ "$prev" = "-P" ] && case "$a" in temp:*) ;; *) dir="$a";; esac; prev="$a"; done
case "$last" in
  *previewfail*) echo 'ERROR: Video unavailable' >&2; exit 1;;
  *preview*) printf AUDIODATA; exit 0;;
  ytsearch20:*) echo '{"_type":"playlist","title":"x","entries":[{"_type":"url","url":"https://www.youtube.com/channel/UC1","title":"Chan"},{"_type":"url","url":"https://www.youtube.com/watch?v=a","title":"A","channel":"Ch","duration":61,"thumbnails":[{"url":"t1"},{"url":"t2"}]}]}'; exit 0;;
  *info*) echo '{"_type":"video","title":"Clip","webpage_url":"https://youtu.be/info","formats":[{"vcodec":"h264","width":1080,"height":1920},{"vcodec":"none"}]}'; exit 0;;
  *fail*) echo 'ERROR: Video unavailable' >&2; exit 1;;
esac
echo '@@META@@{"title":"Fake \u00fc title","thumbnail":"t","uploader":"u","duration":12}'
echo '@@STREAMS@@["137","140"]'
echo '@@PROGRESS@@downloading|50|100|NA|10|5'
case "$last" in *slow*) sleep 30;; esac
echo '@@PROGRESS@@finished|100|100|NA|NA|NA'
echo '@@PROGRESS@@finished|10|10|NA|NA|NA'
echo '@@POST@@started'
echo data > "$dir/Fake ü.mp4"
echo "@@FILE@@$dir/Fake ü.mp4"
`

type fakeTagger struct {
	match   bool
	noCover bool
	err     error
	written []Tags
}

func (f *fakeTagger) Match(_ context.Context, title, artist string, _ float64) (Tags, bool, error) {
	return Tags{Title: title, Artist: artist, Album: "Found", CoverID: "c"}, f.match, f.err
}

func (f *fakeTagger) Write(_ context.Context, _ string, t Tags) error {
	if f.noCover && t.CoverID != "" {
		return errCover
	}
	f.written = append(f.written, t)
	return nil
}

type testEnv struct {
	tagger *fakeTagger
	cfg    Config
	m      *Manager
	srv    *httptest.Server
}

func setup(t *testing.T, mod func(*Config)) *testEnv {
	t.Helper()
	root := t.TempDir()
	cfg := Config{
		DownloadDir: filepath.Join(root, "dl"), ConfigDir: root, TempDir: filepath.Join(root, "tmp"),
		YtDlp: filepath.Join(root, "yt-dlp"), FFmpeg: filepath.Join(root, "ffmpeg"), MaxConcurrent: 1, AllowedHosts: []string{"youtube.com", "youtu.be"},
	}
	for _, d := range []string{cfg.DownloadDir, cfg.TempDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(cfg.YtDlp, []byte(fakeYtDlp), 0o755); err != nil {
		t.Fatal(err)
	}
	// Stands in for the conversion to MP3.
	if err := os.WriteFile(cfg.FFmpeg, []byte("#!/bin/sh\nexec tr A-Z a-z\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if mod != nil {
		mod(&cfg)
	}
	yt := &YtDlp{cfg: cfg}
	tagger := &fakeTagger{}
	settings, err := LoadSettings(filepath.Join(root, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(yt, tagger, cfg.DownloadDir, filepath.Join(root, "state.json"), cfg.MaxConcurrent,
		func() bool { return settings.Get().Organize })
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	srv := httptest.NewServer(NewServer(cfg, yt, NewMetadata("python3"), settings, m, done))
	t.Cleanup(func() { close(done); srv.Close(); m.Close() })
	return &testEnv{tagger, cfg, m, srv}
}

func (e *testEnv) req(t *testing.T, method, path, body string, header ...string) (int, http.Header, string) {
	t.Helper()
	r, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, string(b)
}

func (e *testEnv) add(t *testing.T, url string) string {
	t.Helper()
	code, _, body := e.req(t, "POST", "/api/downloads", `{"format":"mp4","quality":"best","items":[{"url":"`+url+`"}]}`)
	if code != 201 {
		t.Fatalf("add: %d %s", code, body)
	}
	return e.m.List()[0].ID
}

func (e *testEnv) wait(t *testing.T, id string, want Status) Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		j, _ := e.m.Get(id)
		if j.Status == want {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("status %q, want %q (%+v)", j.Status, want, j)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDownloadLifecycle(t *testing.T) {
	e := setup(t, nil)
	id := e.add(t, "https://youtu.be/ok")
	j := e.wait(t, id, Completed)
	if j.Title != "Fake ü title" || j.Filename != "Fake ü.mp4" || j.Size != 5 || j.Progress != 100 {
		t.Fatalf("unexpected job %+v", j)
	}
	code, h, body := e.req(t, "GET", "/api/downloads/"+id+"/file", "")
	if code != 200 || body != "data\n" || !strings.Contains(h.Get("Content-Disposition"), "attachment") {
		t.Fatalf("file: %d %q %v", code, body, h)
	}
	if left, _ := os.ReadDir(e.cfg.TempDir); len(left) != 0 {
		t.Fatalf("temp not cleaned: %v", left)
	}
	if code, _, _ := e.req(t, "DELETE", "/api/downloads/"+id+"?file=true", ""); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if left, _ := os.ReadDir(e.cfg.DownloadDir); len(left) != 0 {
		t.Fatalf("file not deleted: %v", left)
	}
}

func TestDeleteKeepsFileSharedWithOtherJob(t *testing.T) {
	e := setup(t, nil)
	a := e.add(t, "https://youtu.be/ok1")
	e.wait(t, a, Completed)
	b := e.add(t, "https://youtu.be/ok2")
	e.wait(t, b, Completed)
	if err := e.m.Delete(a, true); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(e.cfg.DownloadDir); len(left) != 1 {
		t.Fatalf("shared file removed: %v", left)
	}
}

func TestFailureAndRetry(t *testing.T) {
	e := setup(t, nil)
	id := e.add(t, "https://youtu.be/fail")
	if j := e.wait(t, id, Failed); j.Error != "Video unavailable" {
		t.Fatalf("error %q", j.Error)
	}
	if err := e.m.Retry(id); err != nil {
		t.Fatal(err)
	}
	e.wait(t, id, Failed)
}

func TestCancelAndConcurrencyLimit(t *testing.T) {
	e := setup(t, nil)
	slow := e.add(t, "https://youtu.be/slow")
	e.wait(t, slow, Downloading)
	next := e.add(t, "https://youtu.be/ok")
	if j, _ := e.m.Get(next); j.Status != Queued {
		t.Fatalf("limit ignored: %s", j.Status)
	}
	if err := e.m.Delete(slow, false); !errors.Is(err, errState) {
		t.Fatalf("deleting an active job: %v", err)
	}
	if n := e.m.Add([]Job{{URL: "https://youtu.be/slow", Format: "mp4", Quality: "best"}}); n != 0 {
		t.Fatal("duplicate was queued")
	}
	if err := e.m.Cancel(slow); err != nil {
		t.Fatal(err)
	}
	e.wait(t, slow, Canceled)
	e.wait(t, next, Completed)
}

func TestShutdownRequeuesRunningJob(t *testing.T) {
	e := setup(t, nil)
	id := e.add(t, "https://youtu.be/slow")
	e.wait(t, id, Downloading)
	e.m.Close()
	data, err := os.ReadFile(e.m.stateFile)
	if err != nil {
		t.Fatal(err)
	}
	var jobs []Job
	if err := json.Unmarshal(data, &jobs); err != nil || len(jobs) != 1 || jobs[0].Status != Queued {
		t.Fatalf("state: %v %+v", err, jobs)
	}
	if _, err := os.Stat(filepath.Join(e.cfg.TempDir, id)); err != nil {
		t.Fatalf("partial files removed: %v", err)
	}
}

func TestValidation(t *testing.T) {
	e := setup(t, nil)
	for _, u := range []string{"http://localhost/x", "https://evilyoutube.com/x", "https://youtube.com.evil.io/", "file:///etc/passwd", "--exec=id", ""} {
		if code, _, _ := e.req(t, "POST", "/api/info", `{"url":"`+u+`"}`); code != 400 {
			t.Errorf("%q: got %d", u, code)
		}
	}
	if code, _, _ := e.req(t, "POST", "/api/downloads", `{"format":"exe","items":[{"url":"https://youtu.be/ok"}]}`); code != 400 {
		t.Errorf("bad format accepted: %d", code)
	}
	if code, _, _ := e.req(t, "POST", "/api/info", `{"url":"https://youtu.be/info"}`, "Sec-Fetch-Site", "cross-site"); code != 403 {
		t.Errorf("cross-site request accepted: %d", code)
	}
	code, _, body := e.req(t, "POST", "/api/info", `{"url":"https://www.youtube.com/info"}`)
	if code != 200 || !strings.Contains(body, `"maxHeight":1080`) {
		t.Errorf("info: %d %s", code, body)
	}
}

func TestSearch(t *testing.T) {
	e := setup(t, nil)
	code, _, body := e.req(t, "POST", "/api/search", `{"query":"  --exec  cats "}`)
	var info Info
	if err := json.Unmarshal([]byte(body), &info); err != nil || code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	want := Info{Type: "video", URL: "https://www.youtube.com/watch?v=a", Title: "A", Uploader: "Ch", Thumbnail: "t2", Duration: 61}
	if info.Type != "search" || info.Title != "--exec cats" || len(info.Entries) != 1 || info.Entries[0].URL != want.URL ||
		info.Entries[0].Uploader != "Ch" || info.Entries[0].Thumbnail != "t2" {
		t.Errorf("%+v", info)
	}
	for _, q := range []string{"", "   ", strings.Repeat("a", 201)} {
		if code, _, _ := e.req(t, "POST", "/api/search", `{"query":"`+q+`"}`); code != 400 {
			t.Errorf("%q: %d", q, code)
		}
	}
}

func TestPreview(t *testing.T) {
	e := setup(t, nil)
	if code, h, body := e.req(t, "GET", "/api/preview?url=https%3A%2F%2Fyoutu.be%2Fpreview", ""); code != 200 || body != "audiodata" || h.Get("Content-Type") != "audio/mpeg" {
		t.Errorf("%d %q %v", code, body, h)
	}
	if code, _, body := e.req(t, "GET", "/api/preview?url=https%3A%2F%2Fyoutu.be%2Fpreviewfail", ""); code != 502 || !strings.Contains(body, "Video unavailable") {
		t.Errorf("%d %s", code, body)
	}
	if code, _, _ := e.req(t, "GET", "/api/preview?url=http%3A%2F%2Flocalhost%2Fpreview", ""); code != 400 {
		t.Errorf("foreign host: %d", code)
	}
	if left, _ := os.ReadDir(e.cfg.TempDir); len(left) != 0 {
		t.Errorf("temp not cleaned: %v", left)
	}
}

func TestOrganize(t *testing.T) {
	e := setup(t, nil)
	e.tagger.match = true
	body := `{"format":"mp3","autoTags":true,"items":[{"url":"https://youtu.be/%s"}]}`
	e.req(t, "POST", "/api/downloads", fmt.Sprintf(body, "one"))
	first := e.wait(t, e.m.List()[0].ID, Completed)
	if first.Filename != "u/Found/Fake ü title.mp4" {
		t.Fatalf("filename %q", first.Filename)
	}
	code, h, data := e.req(t, "GET", "/api/downloads/"+first.ID+"/file", "")
	if code != 200 || data != "data\n" || !strings.Contains(h.Get("Content-Disposition"), "Fake") || strings.Contains(h.Get("Content-Disposition"), "Found") {
		t.Fatalf("file: %d %q %v", code, data, h)
	}

	// The same tags again must not overwrite the first file.
	e.req(t, "POST", "/api/downloads", fmt.Sprintf(body, "two"))
	var second Job
	for _, j := range e.m.List() {
		if j.ID != first.ID {
			second = e.wait(t, j.ID, Completed)
		}
	}
	if second.Filename != "u/Found/Fake ü title (2).mp4" {
		t.Fatalf("second filename %q", second.Filename)
	}

	// Edited tags move the file, cannot leave the directory and clean up.
	if code, _, body := e.req(t, "PUT", "/api/downloads/"+first.ID+"/tags", `{"title":"../../x","artist":"AC/DC"}`); code != 204 {
		t.Fatalf("tags: %d %s", code, body)
	}
	if j, _ := e.m.Get(first.ID); j.Filename != "AC_DC/_.._x.mp4" {
		t.Fatalf("moved to %q", j.Filename)
	}
	if _, err := os.Stat(filepath.Join(e.cfg.DownloadDir, "AC_DC", "_.._x.mp4")); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first.ID, second.ID} {
		if code, _, body := e.req(t, "DELETE", "/api/downloads/"+id+"?file=true", ""); code != 204 {
			t.Fatalf("delete: %d %s", code, body)
		}
	}
	if left, _ := os.ReadDir(e.cfg.DownloadDir); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

func TestPathPart(t *testing.T) {
	for in, want := range map[string]string{
		"..": "", " . ": "", "a/b\\c": "a_b_c", ".hidden": "hidden", "What?": "What_", "ok ": "ok",
		strings.Repeat("ä", 150): strings.Repeat("ä", 100),
	} {
		if got := pathPart(in); got != want {
			t.Errorf("pathPart(%q) = %q, want %q", in, got, want)
		}
	}
	if p := libraryPath(Tags{Title: "T", Artist: "A"}, ".mp3"); p != "A/T.mp3" {
		t.Error(p)
	}
	if p := libraryPath(Tags{Title: "T"}, ".mp3"); p != "" {
		t.Error(p)
	}
}

func TestSettings(t *testing.T) {
	e := setup(t, nil)
	if _, _, body := e.req(t, "GET", "/api/settings", ""); !strings.Contains(body, `"formats":["mp3","m4a","opus","mp4"]`) {
		t.Fatalf("defaults: %s", body)
	}
	for _, bad := range []string{
		`{"formats":[],"quality":"best"}`, `{"formats":["exe"],"quality":"best"}`,
		`{"formats":["mp3","mp3"],"quality":"best"}`, `{"formats":["mp3"],"quality":"4k"}`,
	} {
		if code, _, _ := e.req(t, "PUT", "/api/settings", bad); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code, _, body := e.req(t, "PUT", "/api/settings", `{"formats":["mp4","opus"],"quality":"720","autoTags":false}`); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	saved, err := LoadSettings(filepath.Join(e.cfg.ConfigDir, "settings.json"))
	if err != nil || saved.Get().Formats[0] != "mp4" || saved.Get().Quality != "720" || saved.Get().AutoTags {
		t.Fatalf("%v %+v", err, saved)
	}
	// A request without a format uses the first configured one.
	e.req(t, "POST", "/api/downloads", `{"items":[{"url":"https://youtu.be/ok"}]}`)
	if j := e.m.List()[0]; j.Format != "mp4" || j.Quality != "720" {
		t.Errorf("%s %s", j.Format, j.Quality)
	}
}

func TestAuth(t *testing.T) {
	e := setup(t, func(c *Config) { c.AuthUser, c.AuthPassword = "u", "p" })
	if code, _, _ := e.req(t, "GET", "/api/downloads", ""); code != 401 {
		t.Errorf("no credentials: %d", code)
	}
	if code, _, _ := e.req(t, "GET", "/api/downloads", "", "Authorization", "Basic dTpw"); code != 200 {
		t.Errorf("valid credentials: %d", code)
	}
	if code, _, _ := e.req(t, "GET", "/api/health", ""); code != 200 {
		t.Errorf("health: %d", code)
	}
}

func TestEvents(t *testing.T) {
	e := setup(t, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	r, _ := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/api/events", nil)
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	e.add(t, "https://youtu.be/ok")
	var got strings.Builder
	buf := make([]byte, 4096)
	for !strings.Contains(got.String(), `"completed"`) {
		n, err := res.Body.Read(buf)
		if err != nil {
			t.Fatalf("%v, got %s", err, got.String())
		}
		got.Write(buf[:n])
	}
}

func TestParseNestedPlaylist(t *testing.T) {
	info, err := parseInfo([]byte(`{"_type":"playlist","title":"C","playlist_count":2,"entries":[{"_type":"playlist","entries":[{"_type":"url","url":"https://youtu.be/a","title":"A"},null]},{"_type":"url","url":"https://youtu.be/b","title":"B"}]}`))
	if err != nil || info.Type != "playlist" || len(info.Entries) != 2 || info.Truncated {
		t.Fatalf("%v %+v", err, info)
	}
}
