package catalog

import (
	"fmt"
	"testing"
	"time"
)

func TestRecentsForUserGroupsPlaysTheWayAPersonPicksThem(t *testing.T) {
	base := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	at := func(minutes int) *time.Time {
		value := base.Add(time.Duration(minutes) * time.Minute)
		return &value
	}

	service := NewService(Seed{
		MusicArtists: []MusicArtist{{ID: "artist-1", Name: "Artist"}},
		MusicAlbums: []MusicAlbum{
			{ID: "album-1", Title: "Album One"},
			{ID: "album-2", Title: "Album Two"},
			{ID: "album-explo", Title: "Drop", IsExplo: true},
		},
		MusicTracks: []MusicTrack{
			{ID: "t1a", Title: "One A", AlbumID: "album-1"},
			{ID: "t1b", Title: "One B", AlbumID: "album-1"},
			{ID: "t2a", Title: "Two A", AlbumID: "album-2"},
			{ID: "t2b", Title: "Two B", AlbumID: "album-2"},
			{ID: "loose", Title: "Loose Single"},
			{ID: "t-explo", Title: "Drop Track", AlbumID: "album-explo", IsExplo: true},
		},
		MusicPlaylists: []MusicPlaylist{
			{ID: "pl-mine", Name: "Mine", OwnerID: "user-1", TrackIDs: []string{"t2a", "t2b"}, TrackCount: 2},
			{ID: "pl-private", Name: "Someone Else's", OwnerID: "user-2", TrackIDs: []string{"t1a"}},
		},
		Audiobooks:      []AudiobookItem{{ID: "book-1"}},
		Podcasts:        []PodcastItem{{ID: "show-1"}},
		PodcastEpisodes: []PodcastEpisode{{ID: "ep-1", PodcastID: "show-1"}, {ID: "ep-2", PodcastID: "show-1"}},
	})

	items := service.RecentsForUser(RecentPlaybackStates{
		Tracks: map[string]PlaybackState{
			"t1a": {LastPlayedAt: at(10)},
			"t1b": {LastPlayedAt: at(12)},
			// Both of album-2's plays came after pl-mine started: that
			// session is the playlist's, not the album's.
			"t2a":     {LastPlayedAt: at(40)},
			"t2b":     {LastPlayedAt: at(44)},
			"loose":   {LastPlayedAt: at(20)},
			"t-explo": {LastPlayedAt: at(50)},
			// A row with no play stamp is not a play.
			"t1b-unplayed": {Favorite: true},
		},
		Playlists: map[string]PlaybackState{
			"pl-mine":    {LastPlayedAt: at(40)},
			"pl-private": {LastPlayedAt: at(5)},
		},
		// The server mirrors every track play onto the album row, playlist
		// plays included (rollupMusicTrackPlayback): album-2's row says 44
		// although nothing of album-2 was played outside pl-mine.
		Albums: map[string]PlaybackState{
			"album-1": {LastPlayedAt: at(12), PlayCount: 2},
			"album-2": {LastPlayedAt: at(44), PlayCount: 2},
		},
		// The book was paused at 30 but has synced position since.
		Audiobooks: map[string]PlaybackState{
			"book-1": {LastPlayedAt: at(30), LastPositionAt: at(35), ProgressSeconds: 900},
		},
		PodcastEpisodes: map[string]PlaybackState{
			"ep-1": {LastPositionAt: at(25)},
			"ep-2": {LastPositionAt: at(28)},
		},
	}, "user-1", 0)

	type entry struct {
		kind     RecentKind
		id       string
		playedAt time.Time
	}
	want := []entry{
		{RecentPlaylist, "pl-mine", *at(40)},
		{RecentAudiobook, "book-1", *at(35)},
		{RecentPodcast, "show-1", *at(28)},
		{RecentSong, "loose", *at(20)},
		{RecentAlbum, "album-1", *at(12)},
	}
	if len(items) != len(want) {
		t.Fatalf("got %d items %#v, want %d", len(items), items, len(want))
	}
	for index, expected := range want {
		got := items[index]
		if got.Kind != expected.kind || got.ID != expected.id || !got.PlayedAt.Equal(expected.playedAt) {
			t.Fatalf("item %d = %s %s @%s, want %s %s @%s",
				index, got.Kind, got.ID, got.PlayedAt, expected.kind, expected.id, expected.playedAt)
		}
	}

	if items[0].Playlist == nil || items[0].Playlist.TrackIDs != nil || items[0].Playlist.TrackCount != 2 {
		t.Fatalf("playlist entity = %#v, want it without its track list", items[0].Playlist)
	}
	if items[1].Audiobook == nil || items[1].Audiobook.Progress.ProgressSeconds != 900 {
		t.Fatalf("audiobook entity = %#v, want the user's progress on it", items[1].Audiobook)
	}
	if items[3].Track == nil || items[3].Track.Title != "Loose Single" {
		t.Fatalf("song entity = %#v", items[3].Track)
	}
	if items[4].Album == nil || items[4].Album.Title != "Album One" || items[4].Album.Playback.PlayCount != 2 {
		t.Fatalf("album entity = %#v", items[4].Album)
	}
}

func TestRecentsForUserKeepsAnAlbumPlayedBeforeThePlaylist(t *testing.T) {
	base := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	at := func(minutes int) *time.Time {
		value := base.Add(time.Duration(minutes) * time.Minute)
		return &value
	}
	service := NewService(Seed{
		MusicAlbums: []MusicAlbum{{ID: "album-1"}},
		MusicTracks: []MusicTrack{{ID: "t1", AlbumID: "album-1"}},
		MusicPlaylists: []MusicPlaylist{
			{ID: "pl", OwnerID: "user-1", TrackIDs: []string{"t1"}},
		},
	})

	items := service.RecentsForUser(RecentPlaybackStates{
		Tracks:    map[string]PlaybackState{"t1": {LastPlayedAt: at(0)}},
		Playlists: map[string]PlaybackState{"pl": {LastPlayedAt: at(30)}},
	}, "user-1", 0)
	if len(items) != 2 || items[0].ID != "pl" || items[1].ID != "album-1" {
		t.Fatalf("items = %#v, want the playlist then the album played before it", items)
	}
}

func TestRecentsForUserCapsTheList(t *testing.T) {
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	seed := Seed{}
	states := RecentPlaybackStates{Audiobooks: map[string]PlaybackState{}}
	for index := range 300 {
		id := fmt.Sprintf("book-%03d", index)
		seed.Audiobooks = append(seed.Audiobooks, AudiobookItem{ID: id})
		playedAt := now.Add(time.Duration(index) * time.Second)
		states.Audiobooks[id] = PlaybackState{LastPlayedAt: &playedAt}
	}
	service := NewService(seed)

	if got := len(service.RecentsForUser(states, "user-1", 0)); got != defaultRecentsLimit {
		t.Fatalf("default limit = %d, want %d", got, defaultRecentsLimit)
	}
	if got := len(service.RecentsForUser(states, "user-1", 5)); got != 5 {
		t.Fatalf("limit 5 = %d", got)
	}
	if got := len(service.RecentsForUser(states, "user-1", 10_000)); got != maxRecentsLimit {
		t.Fatalf("oversized limit = %d, want %d", got, maxRecentsLimit)
	}
}
