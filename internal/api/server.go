package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bouliehaan/samo-server/internal/artistimages"
	"github.com/bouliehaan/samo-server/internal/artistmeta"
	"github.com/bouliehaan/samo-server/internal/bookmarks"
	"github.com/bouliehaan/samo-server/internal/catalog"
	"github.com/bouliehaan/samo-server/internal/channels"
	"github.com/bouliehaan/samo-server/internal/covers"
	"github.com/bouliehaan/samo-server/internal/events"
	"github.com/bouliehaan/samo-server/internal/explo"
	"github.com/bouliehaan/samo-server/internal/extauth"
	"github.com/bouliehaan/samo-server/internal/files"
	"github.com/bouliehaan/samo-server/internal/images"
	"github.com/bouliehaan/samo-server/internal/lastfm"
	"github.com/bouliehaan/samo-server/internal/libraries"
	"github.com/bouliehaan/samo-server/internal/listenbrainz"
	"github.com/bouliehaan/samo-server/internal/log"
	"github.com/bouliehaan/samo-server/internal/loudness"
	"github.com/bouliehaan/samo-server/internal/metadata"
	"github.com/bouliehaan/samo-server/internal/playback"
	"github.com/bouliehaan/samo-server/internal/playlists"
	"github.com/bouliehaan/samo-server/internal/podcastcache"
	"github.com/bouliehaan/samo-server/internal/podcaststream"
	"github.com/bouliehaan/samo-server/internal/radio"
	"github.com/bouliehaan/samo-server/internal/samoradio"
	"github.com/bouliehaan/samo-server/internal/search"
	"github.com/bouliehaan/samo-server/internal/serverid"
	"github.com/bouliehaan/samo-server/internal/sources"
	"github.com/bouliehaan/samo-server/internal/users"
	"github.com/bouliehaan/samo-server/internal/wrapped"
)

type ServerOptions struct {
	DB        *sql.DB
	APIToken  string
	Catalog   *catalog.Service
	Libraries *libraries.Service
	Playback  *playback.Service
	Covers    *covers.Service
	Files     *files.Service
	// Thumbnails renders and caches downscaled artwork. Optional: when nil,
	// image routes serve originals exactly as they did before.
	Thumbnails    *images.Service
	Metadata      *metadata.Service
	MetadataApply *metadata.MetadataApplyService
	Playlists     *playlists.Service
	PodcastStream *podcaststream.Service
	PodcastCache  *podcastcache.Service
	Search        *search.Service
	Bookmarks     *bookmarks.Service
	Radio         *radio.Service
	Sources       *sources.Service
	LastFM        *lastfm.Service
	ListenBrainz  *listenbrainz.Service
	Wrapped       *wrapped.Service
	Explo         *explo.Service
	ExploRemote   *explo.Remote
	// ExploArtClient fetches the covers beside Search for new results; the
	// egress-aware artwork client in production.
	ExploArtClient *http.Client
	ArtistImages   *artistimages.Service
	Events         *events.Hub
	ArtistMeta     *artistmeta.Service
	Users          *users.Service
	// ExtAuth is OIDC and LDAP sign-in. Optional: when nil and DB is set,
	// the server makes its own from DB.
	ExtAuth   *extauth.Service
	Channels  *channels.Service
	SamoRadio *samoradio.Service
	// Loudness levels items sent to a samo-radio device against each other,
	// the same way the channel streamer levels its rotation.
	Loudness *loudness.Service
	// ListenAddr is what the server was bound to. It is how a samo-radio
	// device on this same machine is told to reach Samo, which must not be
	// derived from whatever host a client's request happened to arrive on.
	ListenAddr    string
	ReloadCatalog func(context.Context) error
	// ApplyPlaylist and RemovePlaylist install a single playlist change into
	// the live projection instead of reloading the whole catalog for it. Both
	// are optional: when either is nil the affected handler falls back to
	// ReloadCatalog, so a partially-wired Server (tests, embeddings) stays
	// correct — only slower.
	ApplyPlaylist  func(catalog.MusicPlaylist)
	RemovePlaylist func(string)
	// DisableInitialInternetRadioProbe turns off the fire-and-forget
	// post-create probe. Useful for tests that close DB/tempdirs immediately.
	DisableInitialInternetRadioProbe bool
	StartedAt                        time.Time

	// BaseContext roots the fire-and-forget work handlers kick off — cache
	// warms, explo passes, scrobble delivery. Those must outlive the request
	// that started them but must NOT outlive the process, which is what
	// context.Background() gave them: at shutdown they kept running against a
	// database that was about to close. Pass the process lifetime context.
	BaseContext context.Context
}

type Server struct {
	db                               *sql.DB
	apiToken                         string
	catalog                          *catalog.Service
	libraries                        *libraries.Service
	playback                         *playback.Service
	covers                           *covers.Service
	files                            *files.Service
	thumbnails                       *images.Service
	metadata                         *metadata.Service
	metadataApply                    *metadata.MetadataApplyService
	playlists                        *playlists.Service
	podcastStream                    *podcaststream.Service
	podcastCache                     *podcastcache.Service
	search                           *search.Service
	bookmarks                        *bookmarks.Service
	mux                              *http.ServeMux
	radio                            *radio.Service
	sources                          *sources.Service
	lastfm                           *lastfm.Service
	listenbrainz                     *listenbrainz.Service
	wrapped                          *wrapped.Service
	explo                            *explo.Service
	exploRemote                      *explo.Remote
	exploArt                         *exploArtCache
	artistImages                     *artistimages.Service
	artistMeta                       *artistmeta.Service
	users                            *users.Service
	extAuth                          *extauth.Service
	ssoState                         *ssoState
	channels                         *channels.Service
	samoRadio                        *samoradio.Service
	loudness                         *loudness.Service
	listenAddr                       string
	events                           *events.Hub
	reloadCatalog                    func(context.Context) error
	applyPlaylist                    func(catalog.MusicPlaylist)
	removePlaylist                   func(string)
	disableInitialInternetRadioProbe bool
	baseCtx                          context.Context
	startedAt                        time.Time
	loginLimiter                     *loginLimiter
	devicePairings                   *devicePairings
	healthProbe                      *healthProbe
	serverIDMu                       sync.RWMutex
	serverID                         string
}

// serverIdentity returns this server's stable ID, resolving it from the
// database on first use and caching it for the process lifetime.
//
// The value is additive on every response that carries it, so a lookup failure
// (a database not yet migrated during early boot) yields an empty string and
// the field is omitted rather than failing the request. Only successes are
// cached, so a later call retries.
func (s *Server) serverIdentity(ctx context.Context) string {
	s.serverIDMu.RLock()
	cached := s.serverID
	s.serverIDMu.RUnlock()
	if cached != "" {
		return cached
	}

	if s.db == nil {
		return ""
	}

	id, err := serverid.Ensure(ctx, s.db)
	if err != nil {
		log.Warnf("server identity unavailable: %v", err)
		return ""
	}

	s.serverIDMu.Lock()
	s.serverID = id
	s.serverIDMu.Unlock()
	return id
}

func NewServer(options ServerOptions) http.Handler {
	catalogService := options.Catalog
	if catalogService == nil {
		catalogService = catalog.NewService(catalog.Seed{})
	}
	metadataService := options.Metadata
	if metadataService == nil {
		metadataService = metadata.NewService(metadata.ServiceOptions{})
	}
	radioService := options.Radio
	if radioService == nil {
		radioService, _ = radio.NewService(radio.Config{})
	}
	podcastStreamService := options.PodcastStream
	if podcastStreamService == nil {
		podcastStreamService = podcaststream.New()
	}

	searchService := options.Search
	if searchService == nil {
		searchService = search.New()
	}

	// A hub always exists. Publishing into one with no subscribers is free,
	// and it means no call site has to ask whether events are wired up.
	eventHub := options.Events
	if eventHub == nil {
		eventHub = events.NewHub()
	}

	server := &Server{
		db:                               options.DB,
		apiToken:                         strings.TrimSpace(options.APIToken),
		catalog:                          catalogService,
		libraries:                        options.Libraries,
		playback:                         options.Playback,
		covers:                           options.Covers,
		files:                            options.Files,
		thumbnails:                       options.Thumbnails,
		metadata:                         metadataService,
		metadataApply:                    options.MetadataApply,
		playlists:                        options.Playlists,
		podcastStream:                    podcastStreamService,
		podcastCache:                     options.PodcastCache,
		search:                           searchService,
		bookmarks:                        options.Bookmarks,
		mux:                              http.NewServeMux(),
		radio:                            radioService,
		sources:                          options.Sources,
		lastfm:                           options.LastFM,
		listenbrainz:                     options.ListenBrainz,
		wrapped:                          options.Wrapped,
		explo:                            options.Explo,
		exploRemote:                      options.ExploRemote,
		exploArt:                         newExploArtCache(options.ExploArtClient),
		artistImages:                     options.ArtistImages,
		events:                           eventHub,
		artistMeta:                       options.ArtistMeta,
		users:                            options.Users,
		extAuth:                          options.ExtAuth,
		ssoState:                         newSSOState(),
		channels:                         options.Channels,
		samoRadio:                        options.SamoRadio,
		loudness:                         options.Loudness,
		listenAddr:                       strings.TrimSpace(options.ListenAddr),
		reloadCatalog:                    options.ReloadCatalog,
		applyPlaylist:                    options.ApplyPlaylist,
		removePlaylist:                   options.RemovePlaylist,
		disableInitialInternetRadioProbe: options.DisableInitialInternetRadioProbe,
		baseCtx:                          options.BaseContext,
		startedAt:                        options.StartedAt,
		loginLimiter:                     newLoginLimiter(),
		devicePairings:                   newDevicePairings(),
		healthProbe:                      &healthProbe{},
	}
	if server.startedAt.IsZero() {
		server.startedAt = time.Now()
	}
	if server.baseCtx == nil {
		server.baseCtx = context.Background()
	}
	if server.extAuth == nil && server.db != nil && server.users != nil && server.users.Enabled() {
		server.extAuth = extauth.New(server.db)
	}
	server.routes()
	return WithSecurityHeaders(WithCORS(server))
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /", s.home)
	s.mux.Handle("GET /listen/", s.webClientHandler())
	s.mux.HandleFunc("GET /app", s.appPage)
	s.mux.HandleFunc("GET /app/", s.appPage)
	s.mux.HandleFunc("GET /login", s.loginPage)
	s.mux.HandleFunc("GET /login/", s.loginPage)
	s.mux.HandleFunc("GET /setup", s.setupPage)
	s.mux.HandleFunc("GET /setup/", s.setupPage)
	s.mux.HandleFunc("GET /health", s.health)
	s.mux.HandleFunc("GET /wrapped", s.wrappedPage)
	s.mux.HandleFunc("GET /wrapped/", s.wrappedPage)

	// Browser favicon (public — fetched before login). Light/dark variants are
	// selected by the <link media="(prefers-color-scheme:…)"> tags in the page
	// heads; /favicon.ico is the bare-request fallback browsers ask for on every
	// page, so it gets the full logo.
	s.mux.HandleFunc("GET /favicon-light.png", serveFavicon(faviconLightPNG))
	s.mux.HandleFunc("GET /favicon-dark.png", serveFavicon(faviconDarkPNG))
	s.mux.HandleFunc("GET /favicon.ico", serveFavicon(faviconDarkPNG))

	// Office Code Pro, embedded and served same-origin so the UI is fully
	// styled with no CDN round-trip (see fonts.go). Public — the login and
	// setup pages need the face before any token exists.
	s.mux.Handle("GET /assets/build/", serveBuildAssets())
	s.mux.HandleFunc("GET /assets/fonts/officecodepro-regular.otf", serveFont(officeCodeProRegular))
	s.mux.HandleFunc("GET /assets/fonts/officecodepro-bold.otf", serveFont(officeCodeProBold))

	s.mux.HandleFunc("POST /api/v1/auth/login", s.loginUser)
	s.mux.HandleFunc("GET /pair", s.devicePairingPage)
	s.mux.HandleFunc("POST /api/v1/auth/device/start", s.startDevicePairing)
	s.mux.HandleFunc("POST /api/v1/auth/device/poll", s.pollDevicePairing)
	s.mux.HandleFunc("POST /api/v1/auth/device/approve", s.approveDevicePairing)
	s.handleAPI("POST /api/v1/auth/stream-token", s.issueStreamToken)

	// Single sign-on and LDAP (sso_handlers.go). LDAP needs no routes of its
	// own: it answers through /api/v1/auth/login.
	s.mux.HandleFunc("GET /api/v1/auth/providers", s.getAuthProviders)
	s.mux.HandleFunc("GET /auth/oidc/start", s.startOIDC)
	s.mux.HandleFunc("GET /auth/oidc/callback", s.finishOIDC)
	s.mux.HandleFunc("POST /api/v1/auth/oidc/complete", s.completeOIDC)
	s.handleAPI("GET /api/v1/auth/providers/config", s.getAuthProviderConfig)
	s.handleAPI("PUT /api/v1/auth/providers/config", s.updateAuthProviderConfig)
	s.handleAPI("POST /api/v1/auth/providers/test", s.testAuthProvider)

	// Setup routes intentionally bypass requireUser so a first-time admin
	// can be created without a token. Each handler self-checks whether
	// setup is still pending and falls back to requireAdmin otherwise.
	s.mux.HandleFunc("GET /api/v1/setup/status", s.getSetupStatus)
	s.mux.HandleFunc("POST /api/v1/setup/admin", s.createSetupAdmin)
	s.mux.HandleFunc("GET /api/v1/setup/directories", s.browseSetupDirectories)
	s.mux.HandleFunc("POST /api/v1/setup/libraries", s.createSetupLibrary)
	s.mux.HandleFunc("POST /api/v1/setup/scan", s.runSetupScan)
	s.mux.HandleFunc("POST /api/v1/setup/complete", s.completeSetup)

	s.handleAPI("GET /api/v1/users/me", s.getCurrentUser)
	s.handleAPI("PATCH /api/v1/users/me", s.updateCurrentUser)
	s.handleAPI("GET /api/v1/users/me/tokens", s.listUserTokens)
	s.handleAPI("POST /api/v1/users/me/tokens", s.createUserToken)
	s.handleAPI("DELETE /api/v1/users/me/tokens/{id}", s.revokeUserToken)
	// More specific than {id}, so it wins; token ids are all "token-…".
	s.handleAPI("DELETE /api/v1/users/me/tokens/current", s.revokeCurrentUserToken)
	s.handleAPI("GET /api/v1/users/me/recents", s.listCurrentUserRecents)
	s.handleAPI("GET /api/v1/users/me/subsonic", s.getSubsonicCredential)
	s.handleAPI("POST /api/v1/users/me/subsonic", s.createSubsonicCredential)
	s.handleAPI("DELETE /api/v1/users/me/subsonic", s.deleteSubsonicCredential)
	s.handleAPI("GET /api/v1/users", s.listUsers)
	s.handleAPI("POST /api/v1/users", s.createUser)
	s.handleAPI("PATCH /api/v1/users/{id}", s.updateUser)
	s.handleAPI("DELETE /api/v1/users/{id}", s.deleteUser)
	s.handleAPI("GET /api/v1/users/{id}/identities", s.listUserIdentities)
	s.handleAPI("DELETE /api/v1/users/{id}/identities", s.unlinkUserIdentity)

	s.handleAPI("GET /api/v1/radio/stations", s.listStations)
	s.handleAPI("GET /api/v1/radio/stations/{id}", s.getStation)
	s.handleAPI("GET /api/v1/radio/stations/{id}/now", s.getNow)
	s.handleAPI("GET /api/v1/radio/stations/{id}/schedule", s.getSchedule)

	s.handleAPI("GET /api/v1/radio/admin/stations", s.listRadioStationRecords)
	s.handleAPI("POST /api/v1/radio/admin/stations", s.createRadioStation)
	s.handleAPI("GET /api/v1/radio/admin/stations/{id}", s.getRadioStationRecord)
	s.handleAPI("PATCH /api/v1/radio/admin/stations/{id}", s.updateRadioStation)
	s.handleAPI("DELETE /api/v1/radio/admin/stations/{id}", s.deleteRadioStation)
	s.handleAPI("POST /api/v1/radio/admin/stations/{id}/items", s.addRadioStationItem)
	s.handleAPI("DELETE /api/v1/radio/admin/items/{itemId}", s.deleteRadioStationItem)

	s.handleAPI("GET /api/v1/catalog/overview", s.catalogOverview)
	s.handleAPI("GET /api/v1/catalog/recently-added", s.catalogRecentlyAdded)
	s.handleAPI("GET /api/v1/server/activity", s.serverActivity)
	s.handleAPI("POST /api/v1/catalog/reload", s.postCatalogReload)
	s.handleAPI("GET /api/v1/catalog/manifest", s.catalogManifest)
	s.handleAPI("GET /api/v1/catalog/sync/manifest", s.catalogSyncManifest)

	s.handleAPI("GET /api/v1/libraries", s.listLibraries)
	s.handleAPI("GET /api/v1/libraries/{id}", s.getLibrary)
	s.handleAPI("POST /api/v1/libraries", s.createLibrary)
	s.handleAPI("PATCH /api/v1/libraries/{id}", s.updateLibrary)
	s.handleAPI("DELETE /api/v1/libraries/{id}", s.deleteLibrary)
	s.handleAPI("POST /api/v1/libraries/{id}/scan", s.scanLibrary)
	s.handleAPI("POST /api/v1/scan", s.scanAllLibraries)
	s.handleAPI("GET /api/v1/events", s.eventStream)
	s.handleAPI("GET /api/v1/catalog/events", s.catalogEventStream)
	s.handleAPI("GET /api/v1/scan/jobs", s.listScanJobs)
	s.handleAPI("GET /api/v1/scan/jobs/{id}", s.getScanJob)
	s.handleAPI("POST /api/v1/scan/jobs/{id}/cancel", s.cancelScanJob)
	s.handleAPI("POST /api/v1/scan/cancel", s.cancelActiveScan)
	s.handleAPI("GET /api/v1/missing-files", s.listMissingFiles)
	s.handleAPI("DELETE /api/v1/missing-files", s.removeAllMissingFiles)
	s.handleAPI("DELETE /api/v1/missing-files/{id}", s.removeMissingFile)

	s.handleAPI("GET /api/v1/playback/{kind}/{id}", s.getPlayback)
	s.handleAPI("PUT /api/v1/playback/{kind}/{id}", s.putPlayback)
	s.handleAPI("PATCH /api/v1/playback/{kind}/{id}", s.patchPlayback)

	s.handleAPI("GET /api/v1/lastfm/status", s.getLastFMStatus)
	s.handleAPI("GET /api/v1/lastfm/config", s.getLastFMConfig)
	s.handleAPI("PUT /api/v1/lastfm/config", s.updateLastFMConfig)
	s.handleAPI("DELETE /api/v1/lastfm/config", s.clearLastFMConfig)
	s.handleAPI("POST /api/v1/lastfm/auth/begin", s.beginLastFMAuth)
	s.handleAPI("POST /api/v1/lastfm/auth/complete", s.completeLastFMAuth)
	s.handleAPI("DELETE /api/v1/lastfm/auth/session", s.disconnectLastFM)

	// ListenBrainz needs no application credentials, so there is no config
	// endpoint here — a user's token is the whole connection.
	s.handleAPI("GET /api/v1/listenbrainz/status", s.getListenBrainzStatus)
	s.handleAPI("POST /api/v1/listenbrainz/connect", s.connectListenBrainz)
	s.handleAPI("DELETE /api/v1/listenbrainz/connect", s.disconnectListenBrainz)

	s.handleAPI("GET /api/v1/explo/config", s.getExploConfig)
	s.handleAPI("PUT /api/v1/explo/config", s.updateExploConfig)
	s.handleAPI("DELETE /api/v1/explo/config", s.clearExploConfig)
	s.handleAPI("GET /api/v1/explo/directories", s.browseExploDirectories)
	s.handleAPI("POST /api/v1/explo/reprocess", s.postExploReprocess)
	s.handleAPI("POST /api/v1/explo/keep", s.postExploKeep)
	// User-level (auth-only, no admin): the Explo tab's gate and its ledger.
	s.handleAPI("GET /api/v1/explo/status", s.getExploStatus)
	s.handleAPI("GET /api/v1/explo/discovery/status", s.getExploDiscoveryStatus)
	s.handleAPI("POST /api/v1/explo/connection", s.registerExploConnection)
	s.handleAPI("GET /api/v1/explo/search", s.searchExploSongs)
	s.handleAPI("POST /api/v1/explo/downloads", s.addExploSong)
	s.handleAPI("GET /api/v1/explo/downloads/{id}", s.getExploDownload)
	s.handleAPI("GET /api/v1/explo/albums", s.searchExploAlbums)
	s.handleAPI("GET /api/v1/explo/artists", s.searchExploArtists)
	s.handleAPI("GET /api/v1/explo/artists/{id}", s.getExploArtist)
	s.handleAPI("GET /api/v1/explo/albums/{id}", s.getExploAlbum)
	s.handleAPI("POST /api/v1/explo/albums/{id}/downloads", s.addExploAlbum)
	s.handleAPI("GET /api/v1/explo/albums/{id}/download", s.getExploAlbumDownload)
	s.handleMedia("GET /api/v1/explo/art/{id}", s.serveExploArt)
	s.handleAPI("GET /api/v1/explo/tracks", s.getExploTracks)
	s.handleAPI("POST /api/v1/lastfm/queue/flush", s.flushLastFMQueue)
	s.handleAPI("GET /api/v1/lastfm/queue", s.listLastFMQueue)
	s.handleAPI("GET /api/v1/lastfm/history", s.listLastFMHistory)

	s.handleAPI("POST /api/v1/listenbrainz/queue/flush", s.flushListenBrainzQueue)
	s.handleAPI("GET /api/v1/listenbrainz/queue", s.listListenBrainzQueue)
	s.handleAPI("GET /api/v1/listenbrainz/history", s.listListenBrainzHistory)

	s.handleAPI("POST /api/v1/scrobble/events", s.postScrobbleEvent)
	s.handleAPI("GET /api/v1/wrapped", s.getWrapped)
	s.handleAPI("GET /api/v1/wrapped/settings", s.getWrappedSettings)
	s.handleAPI("PUT /api/v1/wrapped/settings", s.putWrappedSettings)
	s.handleAPI("DELETE /api/v1/wrapped/history", s.deleteWrappedHistory)

	// Media bytes: the routes a stream token opens (auth.go). Everything
	// registered through handleAPI refuses one.
	s.handleMedia("GET /api/v1/media/covers/{id}", s.getExtractedCover)
	s.handleMedia("GET /api/v1/media/covers/{id}/image", s.serveExtractedCover)
	s.handleMedia("GET /api/v1/media/images/{id}/image", s.serveMetadataImage)

	s.handleAPI("GET /api/v1/media/files/{id}", s.getMediaFile)
	s.handleMedia("GET /api/v1/media/files/{id}/stream", s.streamMediaFile)
	s.handleMedia("GET /api/v1/music/tracks/{id}/stream", s.streamMusicTrack)
	s.handleMedia("GET /api/v1/music/albums/{id}/cover", s.serveMusicAlbumCover)
	s.handleMedia("GET /api/v1/audiobooks/{id}/stream", s.streamAudiobook)
	s.handleMedia("GET /api/v1/audiobooks/{id}/cover", s.serveAudiobookCover)
	// Note: /api/v1/podcasts/{id}/cover would clash with the
	// /api/v1/podcasts/episodes/{id} routes — Go's ServeMux can't decide
	// between `/podcasts/episodes/cover` matching either pattern. Cover
	// + stream sit under /shows/ so each podcast verb has an unambiguous
	// path.
	s.handleMedia("GET /api/v1/podcasts/shows/{id}/cover", s.servePodcastCover)
	s.handleAPI("POST /api/v1/podcasts/shows/{id}/cover", s.uploadPodcastCover)
	s.handleAPI("DELETE /api/v1/podcasts/shows/{id}", s.deletePodcastShow)
	s.handleAPI("GET /api/v1/podcasts/shows/{id}/episodes", s.listPodcastShowEpisodes)
	s.handleMedia("GET /api/v1/podcasts/episodes/{id}/stream", s.streamPodcastEpisode)
	s.handleAPI("GET /api/v1/podcasts/cache", s.getPodcastCacheSummary)
	s.handleAPI("DELETE /api/v1/podcasts/cache", s.clearPodcastCache)
	s.handleAPI("GET /api/v1/podcasts/prewarm", s.getPodcastPrewarm)
	s.handleAPI("PUT /api/v1/podcasts/prewarm", s.setPodcastPrewarm)
	s.handleAPI("GET /api/v1/podcasts/cache/limit", s.getPodcastCacheLimit)
	s.handleAPI("PUT /api/v1/podcasts/cache/limit", s.setPodcastCacheLimit)
	s.handleAPI("GET /api/v1/podcasts/shows/{id}/prewarm", s.getPodcastShowPrewarm)
	s.handleAPI("PUT /api/v1/podcasts/shows/{id}/prewarm", s.setPodcastShowPrewarm)
	s.handleAPI("GET /api/v1/podcasts/episodes/{id}/cache", s.getPodcastEpisodeCache)
	s.handleAPI("POST /api/v1/podcasts/episodes/{id}/cache", s.cachePodcastEpisode)
	s.handleAPI("DELETE /api/v1/podcasts/episodes/{id}/cache", s.deletePodcastEpisodeCache)

	s.handleAPI("GET /api/v1/metadata/providers", s.listMetadataProviders)
	s.handleAPI("GET /api/v1/metadata/search", s.searchMetadata)
	s.handleAPI("POST /api/v1/metadata/apply/preview", s.previewMetadataApply)
	s.handleAPI("POST /api/v1/metadata/apply", s.applyMetadata)
	s.handleAPI("GET /api/v1/metadata/overrides/{targetKind}/{targetId}", s.getMetadataOverride)
	s.handleAPI("DELETE /api/v1/metadata/overrides/{targetKind}/{targetId}", s.deleteMetadataOverride)
	s.handleAPI("PATCH /api/v1/metadata/overrides/{targetKind}/{targetId}", s.clearMetadataOverrideFields)

	s.handleAPI("GET /api/v1/music/artists", s.listMusicArtists)
	s.handleAPI("GET /api/v1/music/artists/{id}", s.getMusicArtist)
	s.handleAPI("GET /api/v1/music/artists/{id}/albums", s.listMusicArtistAlbums)
	s.handleAPI("GET /api/v1/music/artists/{id}/top-tracks", s.listMusicArtistTopTracks)
	s.handleAPI("GET /api/v1/music/artists/{id}/appears-on", s.listMusicArtistAppearsOn)
	s.handleMedia("GET /api/v1/music/artists/{id}/cover", s.serveMusicArtistCover)
	s.handleAPI("POST /api/v1/music/artists/images/backfill", s.startArtistImageBackfill)
	s.handleAPI("GET /api/v1/music/artists/images/backfill", s.getArtistImageBackfill)
	s.handleAPI("POST /api/v1/music/artists/images/backfill/cancel", s.cancelArtistImageBackfill)
	s.handleAPI("GET /api/v1/music/albums", s.listMusicAlbums)
	s.handleAPI("GET /api/v1/music/albums/{id}", s.getMusicAlbum)
	s.handleAPI("GET /api/v1/music/albums/{id}/tracks", s.listMusicAlbumTracks)
	s.handleAPI("DELETE /api/v1/music/albums/{id}", s.deleteMusicAlbum)
	s.handleAPI("GET /api/v1/music/tracks", s.listMusicTracks)
	s.handleAPI("GET /api/v1/music/tracks/{id}", s.getMusicTrack)
	s.handleAPI("GET /api/v1/music/genres", s.listMusicGenres)
	s.handleAPI("GET /api/v1/music/playlists", s.listMusicPlaylists)
	s.handleAPI("GET /api/v1/music/playlists/{id}", s.getMusicPlaylist)
	s.handleAPI("GET /api/v1/music/playlists/{id}/tracks", s.listMusicPlaylistTracks)
	s.handleMedia("GET /api/v1/music/playlists/{id}/cover", s.serveMusicPlaylistCover)
	s.handleAPI("POST /api/v1/music/playlists/{id}/cover", s.uploadMusicPlaylistCover)
	s.handleAPI("POST /api/v1/music/playlists", s.createMusicPlaylist)
	s.handleAPI("POST /api/v1/music/playlists/import", s.importMusicPlaylist)
	s.handleAPI("POST /api/v1/music/playlists/explo-import", s.importExploPlaylist)
	s.handleAPI("GET /api/v1/music/playlists/{id}/import", s.getExploPlaylistImport)
	s.handleAPI("POST /api/v1/music/playlists/{id}/import/retry", s.retryExploPlaylistImport)
	s.handleAPI("PATCH /api/v1/music/playlists/{id}", s.updateMusicPlaylist)
	s.handleAPI("DELETE /api/v1/music/playlists/{id}", s.deleteMusicPlaylist)
	s.handleAPI("GET /api/v1/music/browse/favorites", s.browseMusicFavorites)
	s.handleAPI("GET /api/v1/music/browse/starred", s.browseMusicStarred)
	s.handleAPI("GET /api/v1/music/browse/recently-played", s.browseMusicRecentlyPlayed)
	s.handleAPI("GET /api/v1/music/browse/recently-added", s.browseMusicRecentlyAdded)
	s.handleAPI("GET /api/v1/music/browse/unplayed", s.browseMusicUnplayed)
	s.handleAPI("GET /api/v1/music/browse/discovery", s.browseMusicDiscovery)
	s.handleAPI("GET /api/v1/home/heroes", s.getHomeHeroes)
	s.handleAPI("GET /api/v1/music/search", s.searchMusic)

	// Audiobook domain. Music, audiobooks, podcasts, and radio are all
	// independent product domains in Samo. Their URL namespaces match.
	s.handleAPI("GET /api/v1/audiobooks", s.listAudiobooks)
	s.handleAPI("GET /api/v1/audiobooks/{id}", s.getAudiobook)
	s.handleAPI("DELETE /api/v1/audiobooks/{id}", s.deleteAudiobook)
	s.handleAPI("GET /api/v1/audiobooks/{id}/bookmarks", s.listAudiobookBookmarks)
	s.handleAPI("POST /api/v1/audiobooks/{id}/bookmarks", s.createAudiobookBookmark)
	s.handleAPI("GET /api/v1/audiobooks/{id}/sessions", s.listAudiobookSessions)
	s.handleAPI("GET /api/v1/audiobooks/search", s.searchAudiobooks)
	s.handleAPI("GET /api/v1/contributors", s.listContributors)
	s.handleAPI("GET /api/v1/contributors/{id}", s.getContributor)
	s.handleAPI("GET /api/v1/contributors/{id}/audiobooks", s.listContributorAudiobooks)
	s.handleAPI("GET /api/v1/series", s.listSeries)
	s.handleAPI("GET /api/v1/series/{id}", s.getSeries)
	s.handleAPI("GET /api/v1/series/{id}/audiobooks", s.listSeriesAudiobooks)
	s.handleAPI("GET /api/v1/bookmarks", s.listUserBookmarks)
	s.handleAPI("PATCH /api/v1/bookmarks/{id}", s.updateBookmark)
	s.handleAPI("DELETE /api/v1/bookmarks/{id}", s.deleteBookmark)
	s.handleAPI("GET /api/v1/collections", s.listCollections)
	s.handleAPI("POST /api/v1/collections", s.createCollection)
	s.handleAPI("GET /api/v1/collections/{id}", s.getCollection)
	s.handleAPI("PATCH /api/v1/collections/{id}", s.updateCollection)
	s.handleAPI("DELETE /api/v1/collections/{id}", s.deleteCollection)
	s.handleAPI("GET /api/v1/listening-sessions", s.listListeningSessions)

	// Podcast domain. Shows and episodes are split into separate
	// /shows/ and /episodes/ prefixes; that keeps the ServeMux happy and
	// makes the URL shape match the data model.
	s.handleAPI("GET /api/v1/podcasts", s.listPodcasts)
	s.handleAPI("GET /api/v1/podcasts/shows/{id}", s.getPodcast)
	s.handleAPI("GET /api/v1/podcasts/episodes", s.listPodcastEpisodes)
	s.handleAPI("GET /api/v1/podcasts/episodes/{id}", s.getPodcastEpisode)
	s.handleAPI("GET /api/v1/podcasts/search", s.searchPodcasts)
	s.handleAPI("GET /api/v1/podcasts/feeds", s.listPodcastFeeds)
	s.handleAPI("POST /api/v1/podcasts/feeds", s.createPodcastFeed)
	s.handleAPI("POST /api/v1/podcasts/shows/{id}/feeds", s.attachPodcastShowFeed)
	s.handleAPI("GET /api/v1/podcasts/feeds/{id}", s.getPodcastFeed)
	s.handleAPI("PATCH /api/v1/podcasts/feeds/{id}", s.updatePodcastFeed)
	s.handleAPI("POST /api/v1/podcasts/feeds/poll", s.runPodcastPollCycle)
	s.handleAPI("POST /api/v1/podcasts/feeds/{id}/refresh", s.refreshPodcastFeed)
	s.handleAPI("DELETE /api/v1/podcasts/feeds/{id}", s.deletePodcastFeed)

	s.handleAPI("GET /api/v1/internet-radio/stations", s.listInternetRadioStations)
	s.handleAPI("POST /api/v1/internet-radio/stations", s.createInternetRadioStation)
	s.handleAPI("GET /api/v1/internet-radio/stations/{id}", s.getInternetRadioStation)
	s.handleAPI("PATCH /api/v1/internet-radio/stations/{id}", s.updateInternetRadioStation)
	s.handleAPI("DELETE /api/v1/internet-radio/stations/{id}", s.deleteInternetRadioStation)
	s.handleAPI("POST /api/v1/internet-radio/stations/{id}/probe", s.probeInternetRadioStation)
	s.handleAPI("POST /api/v1/internet-radio/stations/{id}/cover", s.uploadInternetRadioCover)
	s.handleAPI("POST /api/v1/internet-radio/stations/probe", s.runInternetRadioProbeCycle)

	// Discovered, never configured — see station_directory.go. Answers
	// available=false when nothing is running, which is the common case.
	s.handleAPI("GET /api/v1/station-directory", s.getStationDirectory)

	s.mux.HandleFunc("GET /radio/{id}/playlist.m3u", s.playlist)
	s.mux.HandleFunc("GET /radio/{id}/stream", s.stream)
	// Public like the other stream routes: an <audio> element cannot send an
	// Authorization header. Four path segments, so it does not collide with
	// /internet-radio/{id}/stream.
	s.mux.HandleFunc("GET /internet-radio/directory/{id}/stream", s.streamStationDirectoryChannel)
	s.mux.HandleFunc("GET /internet-radio/{id}/playlist.m3u", s.internetRadioPlaylist)
	s.mux.HandleFunc("GET /internet-radio/{id}/stream", s.internetRadioStream)

	// Channels: Samo-native 24/7 programmed radio. Admin CRUD lives
	// under /api/v1/channels/*; public stream + M3U live at /channels/*
	// so HLS/podcast-app/m3u-friendly tools can subscribe directly.
	s.handleAPI("GET /api/v1/channels", s.listChannels)
	s.handleAPI("POST /api/v1/channels", s.createChannel)
	s.handleAPI("GET /api/v1/channels/{id}", s.getChannel)
	s.handleAPI("PATCH /api/v1/channels/{id}", s.updateChannel)
	s.handleAPI("DELETE /api/v1/channels/{id}", s.deleteChannel)
	s.handleAPI("GET /api/v1/channels/{id}/sources", s.listChannelSources)
	s.handleAPI("POST /api/v1/channels/{id}/sources", s.createChannelSource)
	s.handleAPI("PATCH /api/v1/channels/{id}/sources/{sourceId}", s.updateChannelSource)
	s.handleAPI("DELETE /api/v1/channels/{id}/sources/{sourceId}", s.deleteChannelSource)
	s.handleAPI("GET /api/v1/channels/{id}/schedule", s.listChannelScheduleRules)
	s.handleAPI("POST /api/v1/channels/{id}/schedule", s.createChannelScheduleRule)
	s.handleAPI("DELETE /api/v1/channels/{id}/schedule/{ruleId}", s.deleteChannelScheduleRule)
	// Artwork, same shape as the internet-radio station upload it sits beside.
	s.handleAPI("POST /api/v1/channels/{id}/cover", s.uploadChannelCover)
	s.handleAPI("DELETE /api/v1/channels/{id}/cover", s.deleteChannelCover)
	s.handleAPI("GET /api/v1/channels/{id}/now", s.channelNowPlaying)
	s.handleAPI("GET /api/v1/channels/{id}/recent", s.channelRecentPlays)
	s.handleAPI("GET /api/v1/channels/{id}/schedule/status", s.channelScheduleStatus)
	// The programming plan is the station-building surface: pools, blocks,
	// anchors, categories and separation. The web editor is a client of these.
	s.handleAPI("GET /api/v1/channels/{id}/plan", s.channelPlan)
	s.handleAPI("PUT /api/v1/channels/{id}/plan", s.putChannelPlan)
	s.handleAPI("DELETE /api/v1/channels/{id}/plan", s.deleteChannelPlan)
	s.handleAPI("GET /api/v1/channels/{id}/why", s.channelWhy)
	s.handleAPI("GET /api/v1/channels/{id}/obligations", s.channelObligations)
	s.handleAPI("POST /api/v1/channels/{id}/preview", s.channelPreviewNext)
	// Skipping is a listener action, not administration — anyone tuned in can
	// decide they are not in the mood.
	s.handleAPI("POST /api/v1/channels/{id}/skip", s.skipChannel)
	s.handleAPI("POST /api/v1/channels/{id}/previous", s.previousChannel)
	s.handleAPI("DELETE /api/v1/channels/{id}/skips", s.clearChannelSkips)
	// Channel playlist and stream are media routes, so a stream_token query
	// param works for <audio src=...> in browsers without forcing every
	// listener URL to carry a real Authorization header. Same pattern as
	// /api/v1/music/tracks/{id}/stream.
	s.handleMedia("GET /channels/{id}/playlist.m3u", s.channelPlaylist)
	s.handleMedia("GET /channels/{id}/stream", s.channelStream)
	// The same pipe under the API namespace, for Samo's own clients.
	//
	// Identical handler and identical auth. What differs is the prefix, and to
	// a client that prefix is load-bearing: the desktop and phone both decide "is this a Samo stream URL I can re-home
	// and re-token" by looking for /api/v1/ in the path. A listener URL
	// without it is one nobody can mint a fresh stream token for, so a channel
	// left on for longer than a token lives dies on the next reconnect with no
	// way back. Serving the audio from both places costs a route and makes a
	// channel an ordinary Samo stream to every client that already knows how
	// to hold one open.
	s.handleMedia("GET /api/v1/channels/{id}/stream", s.channelStream)

	// samo-radio: headless players wired into a physical audio output. Every
	// client reaches a device through here rather than talking to it directly,
	// so control works from anywhere Samo works and the daemon never needs its
	// own accounts or TLS.
	//
	// Registration and configuration are admin-gated inside the handlers;
	// listing, status and transport are open to any signed-in user, because
	// "play this in the kitchen" is a normal thing for a household member to
	// do and is no more privileged than playing it on their phone.
	s.handleAPI("GET /api/v1/samo-radio/devices", s.listSamoRadioDevices)
	s.handleAPI("POST /api/v1/samo-radio/devices", s.createSamoRadioDevice)
	s.handleAPI("GET /api/v1/samo-radio/devices/{id}", s.getSamoRadioDevice)
	s.handleAPI("PATCH /api/v1/samo-radio/devices/{id}", s.updateSamoRadioDevice)
	s.handleAPI("DELETE /api/v1/samo-radio/devices/{id}", s.deleteSamoRadioDevice)
	s.handleAPI("POST /api/v1/samo-radio/devices/{id}/pair", s.pairSamoRadioDevice)
	s.handleAPI("GET /api/v1/samo-radio/devices/{id}/state", s.samoRadioDeviceState)
	s.handleAPI("GET /api/v1/samo-radio/devices/{id}/outputs", s.samoRadioDeviceOutputs)
	s.handleAPI("PATCH /api/v1/samo-radio/devices/{id}/settings", s.updateSamoRadioDeviceSettings)
	s.handleAPI("POST /api/v1/samo-radio/devices/{id}/play", s.playToSamoRadioDevice)
	s.handleAPI("POST /api/v1/samo-radio/devices/{id}/seek", s.seekSamoRadioDevice)
	s.handleAPI("POST /api/v1/samo-radio/devices/{id}/volume", s.setSamoRadioDeviceVolume)
	for _, action := range []string{"pause", "resume", "next", "next-kind", "previous", "stop", "standby"} {
		s.handleAPI("POST /api/v1/samo-radio/devices/{id}/"+action, s.samoRadioDeviceCommand(action))
	}

	// Subsonic compatibility surface. Mounted last and entirely additive: it
	// carries its own auth (the protocol's own scheme) and reuses the native
	// streaming and scrobble handlers, so nothing above changes.
	s.registerSubsonic()
}

type stationResponse struct {
	radio.StationSummary
	Now         *radio.ProgramSlot `json:"now,omitempty"`
	StreamURL   string             `json:"streamUrl"`
	PlaylistURL string             `json:"playlistUrl"`
}

func (s *Server) listStations(w http.ResponseWriter, r *http.Request) {
	stations := s.radio.ListStations()
	response := make([]stationResponse, 0, len(stations))

	for _, station := range stations {
		item := stationResponse{
			StationSummary: station,
			StreamURL:      publicURL(r, "/radio/"+url.PathEscape(station.ID)+"/stream"),
			PlaylistURL:    publicURL(r, "/radio/"+url.PathEscape(station.ID)+"/playlist.m3u"),
		}
		if now, err := s.radio.CurrentSlot(station.ID, time.Now().UTC()); err == nil {
			item.Now = &now
		}
		response = append(response, item)
	}

	writeJSON(w, http.StatusOK, response)
}

type stationDetailResponse struct {
	stationResponse
	Upcoming []radio.ProgramSlot `json:"upcoming"`
}

func (s *Server) getStation(w http.ResponseWriter, r *http.Request) {
	stationID := r.PathValue("id")
	station, ok := s.radio.Station(stationID)
	if !ok {
		writeError(w, http.StatusNotFound, "station not found")
		return
	}

	now, _ := s.radio.CurrentSlot(station.ID, time.Now().UTC())
	upcoming, err := s.radio.Upcoming(station.ID, time.Now().UTC(), 12)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, stationDetailResponse{
		stationResponse: stationResponse{
			StationSummary: station,
			Now:            &now,
			StreamURL:      publicURL(r, "/radio/"+url.PathEscape(station.ID)+"/stream"),
			PlaylistURL:    publicURL(r, "/radio/"+url.PathEscape(station.ID)+"/playlist.m3u"),
		},
		Upcoming: upcoming,
	})
}

func (s *Server) getNow(w http.ResponseWriter, r *http.Request) {
	slot, err := s.radio.CurrentSlot(r.PathValue("id"), time.Now().UTC())
	if errors.Is(err, radio.ErrStationNotFound) {
		writeError(w, http.StatusNotFound, "station not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, slot)
}

func (s *Server) getSchedule(w http.ResponseWriter, r *http.Request) {
	from := time.Now().UTC()
	if rawFrom := strings.TrimSpace(r.URL.Query().Get("from")); rawFrom != "" {
		parsed, err := time.Parse(time.RFC3339, rawFrom)
		if err != nil {
			writeError(w, http.StatusBadRequest, "from must be an RFC3339 timestamp")
			return
		}
		from = parsed.UTC()
	}

	limit := 24
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil {
			writeError(w, http.StatusBadRequest, "limit must be a number")
			return
		}
		limit = parsed
	}

	slots, err := s.radio.Upcoming(r.PathValue("id"), from, limit)
	if errors.Is(err, radio.ErrStationNotFound) {
		writeError(w, http.StatusNotFound, "station not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, slots)
}

func (s *Server) playlist(w http.ResponseWriter, r *http.Request) {
	station, ok := s.radio.Station(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "station not found")
		return
	}

	w.Header().Set("Content-Type", "audio/x-mpegurl; charset=utf-8")
	_, _ = fmt.Fprintf(w, "#EXTM3U\n#EXTINF:-1,%s\n%s\n", station.Name, publicURL(r, "/radio/"+url.PathEscape(station.ID)+"/stream"))
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	stationID := r.PathValue("id")
	contentType, ok := s.radio.ContentType(stationID)
	if !ok {
		writeError(w, http.StatusNotFound, "station not found")
		return
	}
	if _, err := s.radio.CurrentSlot(stationID, time.Now().UTC()); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
		w = flushWriter{ResponseWriter: w, flusher: flusher}
	}

	err := s.radio.Stream(r.Context(), stationID, time.Now().UTC(), w)
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Warnf("radio stream failed: %v", err)
	}
}

func tokenFromRequest(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		return strings.TrimSpace(auth[len("bearer "):])
	}
	return strings.TrimSpace(r.Header.Get("X-Samo-Token"))
}

func publicURL(r *http.Request, path string) string {
	scheme := "http"
	if forwardedProto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); forwardedProto != "" {
		scheme = strings.Split(forwardedProto, ",")[0]
	} else if r.TLS != nil {
		scheme = "https"
	}

	return scheme + "://" + r.Host + path
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Warnf("failed to write json response: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

type flushWriter struct {
	http.ResponseWriter
	flusher http.Flusher
}

func (w flushWriter) Write(data []byte) (int, error) {
	n, err := w.ResponseWriter.Write(data)
	if n > 0 {
		w.flusher.Flush()
	}
	return n, err
}

// home is the front door. Setup pending → wizard. Otherwise → /app (which
// handles its own login bounce when no token is present). No standalone
// landing page; the dashboard is the product.
func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	if status, err := s.computeSetupStatus(r.Context()); err == nil && status.NeedsSetup {
		http.Redirect(w, r, "/setup", http.StatusFound)
		return
	}
	// The player is everyone's front page; admins open the dashboard from it.
	http.Redirect(w, r, "/listen/", http.StatusFound)
}
