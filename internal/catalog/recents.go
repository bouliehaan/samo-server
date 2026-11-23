package catalog

import (
	"sort"
	"time"
)

const (
	defaultRecentsLimit = 80
	maxRecentsLimit     = 200

	// playlistPlaySlack is how far before a playlist's lastPlayedAt a track
	// play still counts as part of that playlist session. The client stamps
	// the first track a moment before the playlist itself (track PATCH, then
	// playlist PATCH), so without the slack the opening track of every
	// playlist session would surface its album on its own.
	playlistPlaySlack = time.Minute
)

// RecentKind names what a Recents entry opens. The values are the client's
// own recent-item types, so an entry maps across without a lookup table.
type RecentKind string

const (
	RecentAlbum     RecentKind = "album"
	RecentPlaylist  RecentKind = "playlist"
	RecentSong      RecentKind = "song"
	RecentAudiobook RecentKind = "audiobook"
	RecentPodcast   RecentKind = "podcast"
)

// RecentItem is one entry of a user's Recents: what was played, when, and
// the entity itself so a client can draw it without a second request.
// Exactly one of the entity pointers is set, matching Kind.
type RecentItem struct {
	Kind      RecentKind     `json:"kind"`
	ID        string         `json:"id"`
	PlayedAt  time.Time      `json:"playedAt"`
	Album     *MusicAlbum    `json:"album,omitempty"`
	Playlist  *MusicPlaylist `json:"playlist,omitempty"`
	Track     *MusicTrack    `json:"track,omitempty"`
	Audiobook *AudiobookItem `json:"audiobook,omitempty"`
	Podcast   *PodcastItem   `json:"podcast,omitempty"`
}

// RecentPlaybackStates is one user's user_playback rows, keyed by target ID,
// one map per target kind. Artist rows are not among them: the server stamps
// an artist on every play of their tracks (rollupMusicTrackPlayback), so an
// artist row never says more than its albums already do.
type RecentPlaybackStates struct {
	Tracks          map[string]PlaybackState
	Albums          map[string]PlaybackState
	Playlists       map[string]PlaybackState
	Audiobooks      map[string]PlaybackState
	Podcasts        map[string]PlaybackState
	PodcastEpisodes map[string]PlaybackState
}

// RecentsForUser rebuilds a user's Recents from what the server recorded
// them playing, newest first.
//
// Clients keep Recents locally too, but only locally: clearing a browser's
// site data or signing in somewhere new left the list empty although every
// play was on record here. This is the record read back in the shape of that
// list, at the level a person picks things — an album rather than each of
// its tracks, a show rather than each episode:
//
//   - a track play surfaces its album; only a track with no album to open
//     surfaces as a song.
//   - a track played after a playlist containing it was started belongs to
//     that playlist session and surfaces nothing of its own, or every
//     playlist play would bury Recents under the albums of its tracks.
//   - an album's own row is not consulted for when it was played: the
//     server stamps it on every play of its tracks, playlist plays
//     included, so only the track rows can tell the two apart.
//   - an episode play surfaces its show.
//   - artists never surface; their rows are the same mirror, and the
//     albums already stand for their tracks.
//
// Explo is left out, as in every other library view, and a playlist the
// user can no longer see is skipped. Radio is not recorded per user, so it
// is never here.
func (s *Service) RecentsForUser(states RecentPlaybackStates, userID string, limit int) []RecentItem {
	if limit <= 0 {
		limit = defaultRecentsLimit
	}
	if limit > maxRecentsLimit {
		limit = maxRecentsLimit
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	var out []RecentItem

	playlistSession := map[string]time.Time{}
	for id, state := range states.Playlists {
		playedAt, ok := recentPlayedAt(state)
		if !ok {
			continue
		}
		playlist, ok := s.playlistByID[id]
		if !ok || !PlaylistVisibleToUser(playlist, userID) {
			continue
		}
		for _, trackID := range playlist.TrackIDs {
			if playedAt.After(playlistSession[trackID]) {
				playlistSession[trackID] = playedAt
			}
		}
		playlist.Playback = state
		// The track list is the heavy part of a playlist and nothing a
		// Recents entry draws; TrackCount still says how long it is.
		playlist.TrackIDs = nil
		out = append(out, RecentItem{Kind: RecentPlaylist, ID: id, PlayedAt: playedAt, Playlist: &playlist})
	}

	albumPlayedAt := map[string]time.Time{}
	for id, state := range states.Tracks {
		playedAt, ok := recentPlayedAt(state)
		if !ok {
			continue
		}
		track, ok := s.musicTrackByID[id]
		if !ok || track.IsExplo {
			continue
		}
		if session, ok := playlistSession[id]; ok && !playedAt.Before(session.Add(-playlistPlaySlack)) {
			continue
		}
		if album, ok := s.musicAlbumByID[track.AlbumID]; ok && !album.IsExplo {
			if playedAt.After(albumPlayedAt[album.ID]) {
				albumPlayedAt[album.ID] = playedAt
			}
			continue
		}
		track.Playback = state
		out = append(out, RecentItem{Kind: RecentSong, ID: id, PlayedAt: playedAt, Track: &track})
	}
	for id, playedAt := range albumPlayedAt {
		album, ok := s.musicAlbumByID[id]
		if !ok || album.IsExplo {
			continue
		}
		if state, ok := states.Albums[id]; ok {
			album.Playback = state
		}
		out = append(out, RecentItem{Kind: RecentAlbum, ID: id, PlayedAt: playedAt, Album: &album})
	}

	for id, state := range states.Audiobooks {
		playedAt, ok := recentPlayedAt(state)
		if !ok {
			continue
		}
		audiobook, ok := s.audiobookByID[id]
		if !ok {
			continue
		}
		audiobook.Progress = state
		out = append(out, RecentItem{Kind: RecentAudiobook, ID: id, PlayedAt: playedAt, Audiobook: &audiobook})
	}

	showPlayedAt := map[string]time.Time{}
	for id, state := range states.Podcasts {
		if playedAt, ok := recentPlayedAt(state); ok {
			showPlayedAt[id] = playedAt
		}
	}
	for id, state := range states.PodcastEpisodes {
		playedAt, ok := recentPlayedAt(state)
		if !ok {
			continue
		}
		episode, ok := s.episodeByID[id]
		if !ok || episode.PodcastID == "" {
			continue
		}
		if playedAt.After(showPlayedAt[episode.PodcastID]) {
			showPlayedAt[episode.PodcastID] = playedAt
		}
	}
	for id, playedAt := range showPlayedAt {
		podcast, ok := s.podcastByID[id]
		if !ok {
			continue
		}
		if state, ok := states.Podcasts[id]; ok {
			podcast.Progress = state
		}
		out = append(out, RecentItem{Kind: RecentPodcast, ID: id, PlayedAt: playedAt, Podcast: &podcast})
	}

	sort.Slice(out, func(i, j int) bool {
		if !out[i].PlayedAt.Equal(out[j].PlayedAt) {
			return out[i].PlayedAt.After(out[j].PlayedAt)
		}
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// recentPlayedAt is when a playback row was last listened to: the later of
// its play stamp and its position stamp. Long-form clients stamp
// lastPlayedAt only on pause or close but lastPositionAt on every progress
// sync, so a book still playing would otherwise read as hours stale.
func recentPlayedAt(state PlaybackState) (time.Time, bool) {
	var latest time.Time
	if state.LastPlayedAt != nil {
		latest = *state.LastPlayedAt
	}
	if state.LastPositionAt != nil && state.LastPositionAt.After(latest) {
		latest = *state.LastPositionAt
	}
	return latest, !latest.IsZero()
}
