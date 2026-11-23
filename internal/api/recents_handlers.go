package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/bouliehaan/samo-server/internal/catalog"
	"github.com/bouliehaan/samo-server/internal/playback"
)

// listCurrentUserRecents is the signed-in user's Recents, rebuilt from their
// playback rows (catalog.RecentsForUser). Clients merge it into the list they
// keep locally, so clearing site data or signing in on a new device brings
// the list back instead of starting it empty.
func (s *Server) listCurrentUserRecents(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.currentUser(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	limit := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			writeError(w, http.StatusBadRequest, "limit must be a non-negative integer")
			return
		}
		limit = parsed
	}
	if s.playback == nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": []catalog.RecentItem{}})
		return
	}

	ctx := r.Context()
	userID := principal.User.ID
	var states catalog.RecentPlaybackStates
	for _, load := range []struct {
		kind playback.TargetKind
		into *map[string]catalog.PlaybackState
	}{
		{playback.TargetMusicTrack, &states.Tracks},
		{playback.TargetMusicAlbum, &states.Albums},
		{playback.TargetMusicPlaylist, &states.Playlists},
		{playback.TargetAudiobook, &states.Audiobooks},
		{playback.TargetPodcast, &states.Podcasts},
		{playback.TargetPodcastEpisode, &states.PodcastEpisodes},
	} {
		loaded, err := s.playback.ListForUser(ctx, userID, load.kind)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		*load.into = loaded
	}

	items := s.catalog.RecentsForUser(states, userID, limit)
	if items == nil {
		items = []catalog.RecentItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
