package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestGuessTags(t *testing.T) {
	for _, c := range []struct{ title, uploader, wantArtist, wantTitle string }{
		{"Rick Astley - Never Gonna Give You Up (Official Video) (4K Remaster)", "Rick Astley", "Rick Astley", "Never Gonna Give You Up"},
		{"Song [Live]", "Band - Topic", "Band", "Song [Live]"},
		{"Halo", "BeyonceVEVO", "Beyonce", "Halo"},
		{"AC/DC – T.N.T. [Official HD Video]", "acdc", "AC/DC", "T.N.T."},
		{"Re-Make", "X", "X", "Re-Make"},
	} {
		if g := guessTags(c.title, c.uploader); g.Artist != c.wantArtist || g.Title != c.wantTitle {
			t.Errorf("%q: got %+v", c.title, g)
		}
	}
}

const mbAnswer = `{"recordings":[
{"title":"Song","length":200000,"artist-credit":[{"name":"Band"}],"releases":[
 {"title":"Hits","status":"Official","date":"1999","release-group":{"id":"g1","primary-type":"Album","secondary-types":["Compilation"]},"media":[{"track-offset":8}]}]},
{"title":"Song","length":201000,"artist-credit":[{"name":"Band","joinphrase":" feat. "},{"name":"Guest"}],"tags":[{"name":"pop","count":1},{"name":"rock","count":5}],"releases":[
 {"title":"Reissue","status":"Official","date":"2010","release-group":{"id":"g3","primary-type":"Album"}},
 {"title":"Debut","status":"Official","date":"1987-11-12","release-group":{"id":"g2","primary-type":"Album"},"media":[{"track-offset":2}]}]}]}`

func TestMatchPrefersOriginalAlbum(t *testing.T) {
	var query string
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls++; calls < maxAttempts {
			w.WriteHeader(503) // overloaded until the last attempt
			return
		}
		query = r.URL.Query().Get("query")
		w.Write([]byte(mbAnswer))
	}))
	defer srv.Close()
	m := NewMetadata("python3")
	m.MusicBrainz, m.interval = srv.URL, time.Millisecond
	got, ok, err := m.Match(t.Context(), `Song (feat. Guest)`, "Band", 200)
	want := Tags{Title: "Song", Artist: "Band feat. Guest", Album: "Debut", AlbumArtist: "Band feat. Guest", Year: "1987", Track: "3", Genre: "rock", CoverID: "g2"}
	if err != nil || !ok || got != want {
		t.Fatalf("%v %v\ngot  %+v\nwant %+v", ok, err, got, want)
	}
	if query != `recording:"Song" AND artist:"Band" AND dur:[185000 TO 215000]` {
		t.Errorf("query %s", query)
	}
	if got, ok, _ := m.Match(t.Context(), "Band", "Song", 200); !ok || got.Artist != want.Artist {
		t.Errorf("swapped names: %v %+v", ok, got)
	}
	if _, ok, _ := m.Match(t.Context(), "Other", "Band", 200); ok {
		t.Error("different title was accepted")
	}
	if _, ok, _ := m.Match(t.Context(), "Song", "Ban", 200); ok {
		t.Error("partial artist name was accepted")
	}
}

func (e *testEnv) addAudio(t *testing.T) Job {
	t.Helper()
	code, _, body := e.req(t, "POST", "/api/downloads", `{"autoTags":true,"items":[{"url":"https://youtu.be/ok"}]}`)
	if code != 201 {
		t.Fatalf("add: %d %s", code, body)
	}
	return e.wait(t, e.m.List()[0].ID, Completed)
}

func TestAutoTags(t *testing.T) {
	for _, c := range []struct {
		match bool
		err   error
		want  TagStatus
	}{{true, nil, TagsMatched}, {false, nil, TagsNone}, {false, errors.New("offline"), TagsFailed}} {
		e := setup(t, nil)
		e.tagger.match, e.tagger.err = c.match, c.err
		j := e.addAudio(t)
		if j.Format != "mp3" || j.TagStatus != c.want || j.Tags.Title != "Fake ü title" || j.Tags.Artist != "u" {
			t.Errorf("want %s, got %+v %+v", c.want, j, j.Tags)
		}
		if (len(e.tagger.written) == 1) != c.match {
			t.Errorf("%s: written %v", c.want, e.tagger.written)
		}
	}
}

func TestAutoTagsWithoutCover(t *testing.T) {
	e := setup(t, nil)
	e.tagger.match, e.tagger.noCover = true, true
	if j := e.addAudio(t); j.TagStatus != TagsMatched || j.Tags.Album != "Found" || j.Tags.CoverID != "" {
		t.Fatalf("%+v %+v", j, j.Tags)
	}
}

func TestEditTags(t *testing.T) {
	e := setup(t, nil)
	path := "/api/downloads/" + e.addAudio(t).ID + "/tags"
	for _, bad := range []string{`{"title":""}`, `{"title":"x","year":"abc"}`, `{"title":"x","coverId":"../../x"}`} {
		if code, _, _ := e.req(t, "PUT", path, bad); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code, _, body := e.req(t, "PUT", path, `{"title":"New","year":"2001"}`); code != 204 {
		t.Fatalf("%d %s", code, body)
	}
	if j := e.m.List()[0]; j.Tags.Title != "New" || j.TagStatus != TagsEdited {
		t.Errorf("%+v", j.Tags)
	}
	video := e.wait(t, e.add(t, "https://youtu.be/ok2"), Completed)
	if err := e.m.SetTags(context.Background(), video.ID, Tags{Title: "x"}); !errors.Is(err, errState) {
		t.Errorf("video tags: %v", err)
	}
}

func TestQuoteEscapesLucene(t *testing.T) {
	if got, want := quote(`a" OR b:\`), `"a\" OR b:\\"`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
