package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bouliehaan/samo-server/internal/catalog"
	"github.com/bouliehaan/samo-server/internal/playback"
	"github.com/bouliehaan/samo-server/internal/storage/storagetest"
)

// Plays go in through the same PATCH the players send, so the album and
// artist rows the server mirrors each track play onto are in the database
// exactly as they are on a real box.
func TestCurrentUserRecentsComeFromTheirOwnPlayback(t *testing.T) {
	ctx := context.Background()
	db := storagetest.Open(t)
	userService, adminToken, userToken := testUserServiceWithTokens(t, ctx, db)
	listener, err := userService.AuthenticateCredentials(ctx, "listener", "listener-pass")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := db.ExecContext(ctx, `
		INSERT INTO libraries (id, name, kind, path) VALUES ('lib-books', 'Books', 'audiobook', '/books');
		INSERT INTO audiobooks (id, library_id, path, duration_seconds, progress_json) VALUES ('book-1', 'lib-books', '/books/one', 600, '{}');
		INSERT INTO music_albums (id, title, track_count) VALUES ('album-1', 'Album', 1), ('album-2', 'Mixed In', 1);
		INSERT INTO music_tracks (id, title, playback_json, added_at, updated_at) VALUES
		  ('track-1', 'Song', '{}', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
		  ('track-2', 'Playlist Song', '{}', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP);
		INSERT INTO music_playlists (id, name, owner_id, public, track_ids_json, track_count, duration_seconds)
		VALUES ('pl-1', 'Mix', '`+listener.User.ID+`', 0, '["track-2"]', 1, 200);
	`); err != nil {
		t.Fatal(err)
	}

	handler := NewServer(ServerOptions{
		Catalog: catalog.NewService(catalog.Seed{
			MusicArtists: []catalog.MusicArtist{{ID: "artist-1", Name: "Artist"}},
			MusicAlbums: []catalog.MusicAlbum{
				{ID: "album-1", Title: "Album"},
				{ID: "album-2", Title: "Mixed In"},
			},
			MusicTracks: []catalog.MusicTrack{
				{ID: "track-1", Title: "Song", AlbumID: "album-1", ArtistIDs: []string{"artist-1"}},
				{ID: "track-2", Title: "Playlist Song", AlbumID: "album-2", ArtistIDs: []string{"artist-1"}},
			},
			MusicPlaylists: []catalog.MusicPlaylist{
				{ID: "pl-1", Name: "Mix", OwnerID: listener.User.ID, TrackIDs: []string{"track-2"}, TrackCount: 1},
			},
			Audiobooks: []catalog.AudiobookItem{{ID: "book-1"}},
		}),
		Playback: playback.New(db),
		Users:    userService,
	})

	serve := func(method, path, token, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	play := func(kind, id, body string) {
		t.Helper()
		if rec := serve(http.MethodPatch, "/api/v1/playback/"+kind+"/"+id, userToken, body); rec.Code != http.StatusOK {
			t.Fatalf("play %s %s: status %d body=%s", kind, id, rec.Code, rec.Body.String())
		}
	}
	recents := func(token, query string) (int, []catalog.RecentItem) {
		t.Helper()
		rec := serve(http.MethodGet, "/api/v1/users/me/recents"+query, token, "")
		var body struct {
			Items []catalog.RecentItem `json:"items"`
		}
		if rec.Code == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode %s: %v", rec.Body.String(), err)
			}
			if body.Items == nil {
				t.Fatalf("items is null, want a list: %s", rec.Body.String())
			}
		}
		return rec.Code, body.Items
	}

	const trackPlay = `{"incrementPlayCount":true,"touchLastPlayedAt":true,"touchLastPositionAt":true}`
	play("music-track", "track-1", trackPlay)
	play("music-playlist", "pl-1", `{"touchLastPlayedAt":true}`)
	play("music-track", "track-2", trackPlay)
	play("audiobook", "book-1", `{"progressSeconds":42,"touchLastPositionAt":true}`)

	code, items := recents(userToken, "")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	var got []string
	for _, item := range items {
		got = append(got, string(item.Kind)+":"+item.ID)
	}
	// track-2 was played in pl-1's session, so neither album-2 (whose row
	// the server stamped anyway) nor artist-1 shows up.
	want := []string{"audiobook:book-1", "playlist:pl-1", "album:album-1"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("recents = %v, want %v", got, want)
	}
	if items[0].Audiobook == nil || items[0].Audiobook.Progress.ProgressSeconds != 42 {
		t.Fatalf("audiobook entity = %#v, want the user's progress on it", items[0].Audiobook)
	}
	if items[2].Album == nil || items[2].Album.Title != "Album" {
		t.Fatalf("album entity = %#v", items[2].Album)
	}

	if code, items := recents(userToken, "?limit=1"); code != http.StatusOK || len(items) != 1 {
		t.Fatalf("limit=1: status %d items %#v", code, items)
	}
	if code, _ := recents(userToken, "?limit=nope"); code != http.StatusBadRequest {
		t.Fatalf("bad limit status = %d, want 400", code)
	}
	if code, _ := recents("", ""); code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d, want 401", code)
	}

	// Another account's plays are theirs alone.
	if code, items := recents(adminToken, ""); code != http.StatusOK || len(items) != 0 {
		t.Fatalf("admin: status %d items %#v, want none", code, items)
	}
}
