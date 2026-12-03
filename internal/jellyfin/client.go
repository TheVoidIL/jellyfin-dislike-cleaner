package jellyfin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const defaultPageSize = 500

// Client is a minimal HTTP client for Jellyfin's REST API.
type Client struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
}

// ServerInfo represents the subset of /System/Info/Public used for startup checks.
type ServerInfo struct {
	ID         string `json:"Id"`
	ServerName string `json:"ServerName"`
	Version    string `json:"Version"`
}

// UserPolicy captures basic user privileges from /Users.
type UserPolicy struct {
	IsAdministrator bool `json:"IsAdministrator"`
}

// User represents a Jellyfin user returned by /Users.
type User struct {
	ID     string     `json:"Id"`
	Name   string     `json:"Name"`
	Policy UserPolicy `json:"Policy"`
}

// UserData mirrors Jellyfin's UserItemDataDto fields used to detect dislikes.
type UserData struct {
	Likes      *bool    `json:"Likes"`
	Rating     *float64 `json:"Rating"`
	IsFavorite bool     `json:"IsFavorite"`
	Played     bool     `json:"Played"`
	PlayCount  int      `json:"PlayCount"`
}

// MediaItem represents a Movie, Series, or Episode returned by /Items.
type MediaItem struct {
	ID                string    `json:"Id"`
	Name              string    `json:"Name"`
	Type              string    `json:"Type"`
	Path              string    `json:"Path"`
	SeriesID          string    `json:"SeriesId"`
	SeriesName        string    `json:"SeriesName"`
	SeasonID          string    `json:"SeasonId"`
	SeasonName        string    `json:"SeasonName"`
	ParentIndexNumber *int      `json:"ParentIndexNumber"`
	IndexNumber       *int      `json:"IndexNumber"`
	UserData          *UserData `json:"UserData"`
}

type itemsResponse struct {
	Items            []MediaItem `json:"Items"`
	TotalRecordCount int         `json:"TotalRecordCount"`
}

// DislikePolicy controls how UserData is evaluated as disliked.
type DislikePolicy struct {
	MatchLikesFalse    bool
	MaxRatingThreshold float64
	SkipFavorites      bool
}

// NewClient constructs a Jellyfin API client.
func NewClient(baseURL, apiKey string, timeout time.Duration) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}
}

// Ping verifies connectivity to Jellyfin via /System/Info/Public.
func (c *Client) Ping(ctx context.Context) (*ServerInfo, error) {
	var info ServerInfo
	if err := c.doJSON(ctx, http.MethodGet, "/System/Info/Public", &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// ResolveUsers resolves configured usernames or user IDs against Jellyfin /Users.
func (c *Client) ResolveUsers(ctx context.Context, targets []string) ([]User, error) {
	var all []User
	if err := c.doJSON(ctx, http.MethodGet, "/Users", &all); err != nil {
		return nil, err
	}

	resolved := make([]User, 0, len(targets))
	seen := make(map[string]struct{}, len(targets))

	for _, target := range targets {
		want := strings.TrimSpace(target)
		wantNorm := NormalizeID(want)
		var matched *User
		for i := range all {
			if strings.EqualFold(all[i].Name, want) || NormalizeID(all[i].ID) == wantNorm {
				matched = &all[i]
				break
			}
		}
		if matched == nil {
			return nil, fmt.Errorf("target Jellyfin user %q not found", target)
		}
		normID := NormalizeID(matched.ID)
		if _, ok := seen[normID]; !ok {
			seen[normID] = struct{}{}
			resolved = append(resolved, *matched)
		}
	}
	return resolved, nil
}

// ListItemsForUser fetches all Movie/Episode/Series items for userID using pagination.
// Note: Jellyfin 12.x's Filters=Dislikes query parameter may include items where Likes is null,
// so we paginate items directly and evaluate UserData.Likes explicitly in Go.
func (c *Client) ListItemsForUser(ctx context.Context, userID string, itemTypes []string) ([]MediaItem, error) {
	var all []MediaItem
	startIndex := 0
	uid := NormalizeID(userID)
	typesParam := strings.Join(itemTypes, ",")

	for {
		q := url.Values{}
		q.Set("UserId", uid)
		q.Set("Recursive", "true")
		q.Set("IncludeItemTypes", typesParam)
		q.Set("Fields", "Path")
		q.Set("StartIndex", strconv.Itoa(startIndex))
		q.Set("Limit", strconv.Itoa(defaultPageSize))

		var page itemsResponse
		if err := c.doJSON(ctx, http.MethodGet, "/Items?"+q.Encode(), &page); err != nil {
			return nil, err
		}
		all = append(all, page.Items...)

		if len(page.Items) == 0 || len(all) >= page.TotalRecordCount || len(page.Items) < defaultPageSize {
			break
		}
		startIndex += len(page.Items)
	}
	return all, nil
}

// TriggerLibraryRefresh starts an asynchronous Jellyfin library scan via POST /Library/Refresh.
func (c *Client) TriggerLibraryRefresh(ctx context.Context) error {
	return c.doJSON(ctx, http.MethodPost, "/Library/Refresh", nil)
}

// IsDisliked determines whether an item's UserData satisfies the configured dislike policy.
func IsDisliked(item MediaItem, policy DislikePolicy) (bool, string) {
	if item.UserData == nil {
		return false, ""
	}
	if policy.SkipFavorites && item.UserData.IsFavorite {
		return false, ""
	}
	if policy.MatchLikesFalse && item.UserData.Likes != nil && !*item.UserData.Likes {
		return true, "likes=false"
	}
	if policy.MaxRatingThreshold > 0 && item.UserData.Rating != nil &&
		*item.UserData.Rating > 0 && *item.UserData.Rating <= policy.MaxRatingThreshold {
		return true, fmt.Sprintf("rating=%.1f", *item.UserData.Rating)
	}
	return false, ""
}

// NormalizeID returns a lowercase, dashless representation of a Jellyfin UUID.
func NormalizeID(id string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(id), "-", ""))
}

func (c *Client) doJSON(ctx context.Context, method, pathAndQuery string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+pathAndQuery, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Emby-Token", c.apiKey)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return fmt.Errorf("read response %s %s: %w", method, pathAndQuery, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 256 {
			msg = msg[:256]
		}
		return fmt.Errorf("jellyfin %s %s returned HTTP %d: %s", method, pathAndQuery, resp.StatusCode, msg)
	}
	if dst != nil && len(body) > 0 {
		if err := json.Unmarshal(body, dst); err != nil {
			return fmt.Errorf("decode %s %s: %w", method, pathAndQuery, err)
		}
	}
	return nil
}
