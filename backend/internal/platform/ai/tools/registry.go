package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Amirh2006/Oryn/backend/internal/adapter/cloudflare"
	"github.com/Amirh2006/Oryn/backend/internal/domain"
)

// Tool represents an executable backend capability available to the AI agent
type Tool interface {
	Name() string
	Description() string
	Parameters() map[string]interface{}
	Execute(ctx context.Context, userID string, rawArgs json.RawMessage) (interface{}, error)
}

// Registry maintains the catalog of available agent tools
type Registry struct {
	tools map[string]Tool
}

func NewRegistry() *Registry {
	return &Registry{
		tools: make(map[string]Tool),
	}
}

func (r *Registry) Register(tool Tool) {
	r.tools[tool.Name()] = tool
}

func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// ToDefinitions exports all tools in Cloudflare / OpenAI function schema format
func (r *Registry) ToDefinitions() []cloudflare.ToolDefinition {
	defs := make([]cloudflare.ToolDefinition, 0, len(r.tools))
	for _, t := range r.tools {
		defs = append(defs, cloudflare.ToolDefinition{
			Type: "function",
			Function: cloudflare.FunctionSchema{
				Name:        t.Name(),
				Description: t.Description(),
				Parameters:  t.Parameters(),
			},
		})
	}
	return defs
}

// BuildDefaultTools constructs and registers all 11 core Oryn agent tools
func BuildDefaultTools(mediaProvider domain.MediaProvider, libraryRepo domain.LibraryRepository, prefRepo domain.PreferencesRepository) *Registry {
	r := NewRegistry()

	r.Register(&SearchMoviesTool{media: mediaProvider})
	r.Register(&SearchSeriesTool{media: mediaProvider})
	r.Register(&DiscoverMoviesTool{media: mediaProvider})
	r.Register(&DiscoverSeriesTool{media: mediaProvider})
	r.Register(&GetMovieDetailsTool{media: mediaProvider})
	r.Register(&GetSeriesDetailsTool{media: mediaProvider})
	r.Register(&GetGenresTool{media: mediaProvider})
	r.Register(&GetSimilarMoviesTool{media: mediaProvider})
	r.Register(&GetUserPreferencesTool{prefs: prefRepo})
	r.Register(&SaveFavoriteTool{library: libraryRepo})
	r.Register(&GetWatchlistTool{library: libraryRepo})

	return r
}

// Tool 1: search_movies
type SearchMoviesTool struct{ media domain.MediaProvider }

func (t *SearchMoviesTool) Name() string { return "search_movies" }
func (t *SearchMoviesTool) Description() string {
	return "Search for movies by title or query keywords with verified TMDB facts."
}
func (t *SearchMoviesTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"query": map[string]interface{}{"type": "string", "description": "The movie title or search query"},
			"page":  map[string]interface{}{"type": "integer", "description": "Page number (default 1)"},
		},
		"required": []string{"query"},
	}
}
func (t *SearchMoviesTool) Execute(ctx context.Context, _ string, raw json.RawMessage) (interface{}, error) {
	var args struct {
		Query string `json:"query"`
		Page  int    `json:"page"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	if args.Page <= 0 {
		args.Page = 1
	}
	return t.media.SearchMedia(ctx, args.Query, domain.MediaTypeMovie, args.Page)
}

// Tool 2: search_series
type SearchSeriesTool struct{ media domain.MediaProvider }

func (t *SearchSeriesTool) Name() string { return "search_series" }
func (t *SearchSeriesTool) Description() string {
	return "Search for TV shows / series by title or keywords with verified TMDB facts."
}
func (t *SearchSeriesTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"query": map[string]interface{}{"type": "string", "description": "The series title or search query"},
			"page":  map[string]interface{}{"type": "integer", "description": "Page number (default 1)"},
		},
		"required": []string{"query"},
	}
}
func (t *SearchSeriesTool) Execute(ctx context.Context, _ string, raw json.RawMessage) (interface{}, error) {
	var args struct {
		Query string `json:"query"`
		Page  int    `json:"page"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	if args.Page <= 0 {
		args.Page = 1
	}
	return t.media.SearchMedia(ctx, args.Query, domain.MediaTypeTV, args.Page)
}

// Tool 3: discover_movies
type DiscoverMoviesTool struct{ media domain.MediaProvider }

func (t *DiscoverMoviesTool) Name() string { return "discover_movies" }
func (t *DiscoverMoviesTool) Description() string {
	return "Discover movies filtered by genre IDs, minimum rating, release year, or sorting order."
}
func (t *DiscoverMoviesTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"genre_ids":    map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "integer"}},
			"min_rating":   map[string]interface{}{"type": "number", "description": "Minimum vote average (e.g. 7.5)"},
			"release_year": map[string]interface{}{"type": "integer", "description": "Release year (e.g. 2023)"},
			"sort_by":      map[string]interface{}{"type": "string", "description": "Sort order, e.g. popularity.desc, vote_average.desc"},
			"page":         map[string]interface{}{"type": "integer", "description": "Page number"},
		},
	}
}
func (t *DiscoverMoviesTool) Execute(ctx context.Context, _ string, raw json.RawMessage) (interface{}, error) {
	var args struct {
		GenreIDs    []int   `json:"genre_ids"`
		MinRating   float64 `json:"min_rating"`
		ReleaseYear int     `json:"release_year"`
		SortBy      string  `json:"sort_by"`
		Page        int     `json:"page"`
	}
	_ = json.Unmarshal(raw, &args)
	if args.Page <= 0 {
		args.Page = 1
	}

	filter := domain.MediaFilter{
		MediaType:   domain.MediaTypeMovie,
		Genres:      args.GenreIDs,
		RatingMin:   args.MinRating,
		ReleaseYear: args.ReleaseYear,
		SortBy:      args.SortBy,
	}
	return t.media.DiscoverMedia(ctx, filter, args.Page)
}

// Tool 4: discover_series
type DiscoverSeriesTool struct{ media domain.MediaProvider }

func (t *DiscoverSeriesTool) Name() string { return "discover_series" }
func (t *DiscoverSeriesTool) Description() string {
	return "Discover TV series filtered by genre IDs, minimum rating, release year, or sorting order."
}
func (t *DiscoverSeriesTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"genre_ids":    map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "integer"}},
			"min_rating":   map[string]interface{}{"type": "number", "description": "Minimum vote average (e.g. 8.0)"},
			"release_year": map[string]interface{}{"type": "integer", "description": "Release year (e.g. 2024)"},
			"sort_by":      map[string]interface{}{"type": "string", "description": "Sort order, e.g. popularity.desc"},
			"page":         map[string]interface{}{"type": "integer", "description": "Page number"},
		},
	}
}
func (t *DiscoverSeriesTool) Execute(ctx context.Context, _ string, raw json.RawMessage) (interface{}, error) {
	var args struct {
		GenreIDs    []int   `json:"genre_ids"`
		MinRating   float64 `json:"min_rating"`
		ReleaseYear int     `json:"release_year"`
		SortBy      string  `json:"sort_by"`
		Page        int     `json:"page"`
	}
	_ = json.Unmarshal(raw, &args)
	if args.Page <= 0 {
		args.Page = 1
	}

	filter := domain.MediaFilter{
		MediaType:   domain.MediaTypeTV,
		Genres:      args.GenreIDs,
		RatingMin:   args.MinRating,
		ReleaseYear: args.ReleaseYear,
		SortBy:      args.SortBy,
	}
	return t.media.DiscoverMedia(ctx, filter, args.Page)
}

// Tool 5: get_movie_details
type GetMovieDetailsTool struct{ media domain.MediaProvider }

func (t *GetMovieDetailsTool) Name() string { return "get_movie_details" }
func (t *GetMovieDetailsTool) Description() string {
	return "Fetch complete verified facts for a specific movie (plot, rating, cast, runtime, release date)."
}
func (t *GetMovieDetailsTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"id": map[string]interface{}{"type": "string", "description": "TMDB movie ID"},
		},
		"required": []string{"id"},
	}
}
func (t *GetMovieDetailsTool) Execute(ctx context.Context, _ string, raw json.RawMessage) (interface{}, error) {
	var args struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || args.ID == "" {
		return nil, fmt.Errorf("invalid or missing movie ID")
	}
	return t.media.GetMediaDetails(ctx, domain.MediaTypeMovie, args.ID)
}

// Tool 6: get_series_details
type GetSeriesDetailsTool struct{ media domain.MediaProvider }

func (t *GetSeriesDetailsTool) Name() string { return "get_series_details" }
func (t *GetSeriesDetailsTool) Description() string {
	return "Fetch complete verified facts for a specific TV series (overview, seasons, rating, cast, episodes)."
}
func (t *GetSeriesDetailsTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"id": map[string]interface{}{"type": "string", "description": "TMDB series ID"},
		},
		"required": []string{"id"},
	}
}
func (t *GetSeriesDetailsTool) Execute(ctx context.Context, _ string, raw json.RawMessage) (interface{}, error) {
	var args struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || args.ID == "" {
		return nil, fmt.Errorf("invalid or missing series ID")
	}
	return t.media.GetMediaDetails(ctx, domain.MediaTypeTV, args.ID)
}

// Tool 7: get_genres
type GetGenresTool struct{ media domain.MediaProvider }

func (t *GetGenresTool) Name() string { return "get_genres" }
func (t *GetGenresTool) Description() string {
	return "Retrieve available genre mappings (IDs to genre names) for movies or TV series."
}
func (t *GetGenresTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"type": map[string]interface{}{"type": "string", "enum": []string{"movie", "tv"}, "description": "Media type (movie or tv)"},
		},
	}
}
func (t *GetGenresTool) Execute(ctx context.Context, _ string, raw json.RawMessage) (interface{}, error) {
	var args struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(raw, &args)
	mType := domain.MediaTypeMovie
	if strings.ToLower(args.Type) == "tv" {
		mType = domain.MediaTypeTV
	}
	return t.media.GetGenres(ctx, mType)
}

// Tool 8: get_similar_movies
type GetSimilarMoviesTool struct{ media domain.MediaProvider }

func (t *GetSimilarMoviesTool) Name() string { return "get_similar_movies" }
func (t *GetSimilarMoviesTool) Description() string {
	return "Retrieve verified movies similar in plot, tone, or theme to a given movie ID."
}
func (t *GetSimilarMoviesTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"id":   map[string]interface{}{"type": "string", "description": "TMDB movie ID"},
			"page": map[string]interface{}{"type": "integer", "description": "Page number"},
		},
		"required": []string{"id"},
	}
}
func (t *GetSimilarMoviesTool) Execute(ctx context.Context, _ string, raw json.RawMessage) (interface{}, error) {
	var args struct {
		ID   string `json:"id"`
		Page int    `json:"page"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || args.ID == "" {
		return nil, fmt.Errorf("invalid or missing movie ID")
	}
	if args.Page <= 0 {
		args.Page = 1
	}
	return t.media.GetSimilarMedia(ctx, domain.MediaTypeMovie, args.ID, args.Page)
}

// Tool 9: get_user_preferences
type GetUserPreferencesTool struct{ prefs domain.PreferencesRepository }

func (t *GetUserPreferencesTool) Name() string { return "get_user_preferences" }
func (t *GetUserPreferencesTool) Description() string {
	return "Retrieve the authenticated user's preferred genres, minimum rating, and language settings."
}
func (t *GetUserPreferencesTool) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
}
func (t *GetUserPreferencesTool) Execute(ctx context.Context, userID string, _ json.RawMessage) (interface{}, error) {
	if userID == "" {
		return map[string]string{"info": "guest session without saved preferences"}, nil
	}
	p, err := t.prefs.GetByUserID(ctx, userID)
	if err != nil {
		return map[string]string{"info": "no preferences configured yet"}, nil
	}
	return p, nil
}

// Tool 10: save_favorite
type SaveFavoriteTool struct{ library domain.LibraryRepository }

func (t *SaveFavoriteTool) Name() string { return "save_favorite" }
func (t *SaveFavoriteTool) Description() string {
	return "Bookmark a verified movie or series into the user's personal favorites list."
}
func (t *SaveFavoriteTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"provider_media_id": map[string]interface{}{"type": "integer", "description": "TMDB media ID"},
			"media_type":        map[string]interface{}{"type": "string", "enum": []string{"movie", "tv"}},
			"title":             map[string]interface{}{"type": "string", "description": "Title of the media"},
			"poster_url":        map[string]interface{}{"type": "string", "description": "Poster path or URL"},
			"rating":            map[string]interface{}{"type": "number", "description": "Vote average"},
			"release_year":      map[string]interface{}{"type": "integer", "description": "Year of release"},
		},
		"required": []string{"provider_media_id", "media_type", "title"},
	}
}
func (t *SaveFavoriteTool) Execute(ctx context.Context, userID string, raw json.RawMessage) (interface{}, error) {
	if userID == "" {
		return nil, fmt.Errorf("guest users cannot bookmark favorites; authentication required")
	}
	var args struct {
		ProviderMediaID int     `json:"provider_media_id"`
		MediaType       string  `json:"media_type"`
		Title           string  `json:"title"`
		PosterURL       string  `json:"poster_url"`
		Rating          float64 `json:"rating"`
		ReleaseYear     int     `json:"release_year"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}

	fav := &domain.FavoriteItem{
		UserID:          userID,
		ProviderName:    "tmdb",
		ProviderMediaID: args.ProviderMediaID,
		MediaType:       args.MediaType,
		Title:           args.Title,
		PosterURL:       args.PosterURL,
		Rating:          args.Rating,
		ReleaseYear:     args.ReleaseYear,
	}
	if err := t.library.AddFavorite(ctx, fav); err != nil {
		return nil, err
	}
	return map[string]string{"message": "successfully saved to favorites"}, nil
}

// Tool 11: get_watchlist
type GetWatchlistTool struct{ library domain.LibraryRepository }

func (t *GetWatchlistTool) Name() string { return "get_watchlist" }
func (t *GetWatchlistTool) Description() string {
	return "Retrieve the authenticated user's current saved favorites and watchlisted titles."
}
func (t *GetWatchlistTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"page":  map[string]interface{}{"type": "integer", "description": "Page number"},
			"limit": map[string]interface{}{"type": "integer", "description": "Items per page"},
		},
	}
}
func (t *GetWatchlistTool) Execute(ctx context.Context, userID string, raw json.RawMessage) (interface{}, error) {
	if userID == "" {
		return map[string]string{"info": "guest session has no saved watchlist"}, nil
	}
	var args struct {
		Page  int `json:"page"`
		Limit int `json:"limit"`
	}
	_ = json.Unmarshal(raw, &args)
	if args.Page <= 0 {
		args.Page = 1
	}
	if args.Limit <= 0 {
		args.Limit = 20
	}
	favs, total, err := t.library.GetFavorites(ctx, userID, args.Page, args.Limit)
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{
		"total": total,
		"items": favs,
	}, nil
}
