package plex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/wushuo894/ani-kino/internal/model"
)

const plexResourcesURL = "https://clients.plex.tv/api/v2/resources?includeHttps=1&includeRelay=1&includeIPv6=1"
const plexClientIdentifier = "anikino-desktop"

type resourceConnection struct {
	URI   string `json:"uri"`
	Local bool   `json:"local"`
	Relay bool   `json:"relay"`
}

// usableServerURL excludes malformed addresses and URLs containing embedded credentials.
func usableServerURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	u.Host = strings.ToLower(u.Host)
	return strings.TrimRight(u.String(), "/")
}

// connectionPriority prefers direct local connections and HTTPS within each network type.
func connectionPriority(conn resourceConnection) int {
	if conn.Relay {
		return 4
	}
	priority := 0
	if !conn.Local {
		priority += 2
	}
	if !strings.HasPrefix(conn.URI, "https:") {
		priority++
	}
	return priority
}

// FetchServerResources exchanges a Plex.tv token for the accessible servers and their own tokens.
func FetchServerResources(ctx context.Context, accountToken string) ([]model.PlexServerResource, error) {
	return fetchServerResources(ctx, &http.Client{Timeout: 10 * time.Second}, plexResourcesURL, accountToken)
}

func fetchServerResources(ctx context.Context, client *http.Client, endpoint, accountToken string) ([]model.PlexServerResource, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", model.UserAgent())
	req.Header.Set("X-Plex-Product", model.AppName)
	req.Header.Set("X-Plex-Client-Identifier", plexClientIdentifier)
	req.Header.Set("X-Plex-Token", accountToken)
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("读取 Plex 服务器失败：%w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("读取 Plex 服务器失败（HTTP %d）", res.StatusCode)
	}
	var resources []struct {
		Name        string               `json:"name"`
		ID          string               `json:"clientIdentifier"`
		Provides    string               `json:"provides"`
		Owned       bool                 `json:"owned"`
		AccessToken string               `json:"accessToken"`
		Connections []resourceConnection `json:"connections"`
	}
	if err := json.NewDecoder(res.Body).Decode(&resources); err != nil {
		return nil, fmt.Errorf("解析 Plex 服务器列表失败：%w", err)
	}
	servers := make([]model.PlexServerResource, 0)
	for _, resource := range resources {
		if resource.ID == "" || strings.TrimSpace(resource.AccessToken) == "" ||
			!slices.Contains(strings.Split(resource.Provides, ","), "server") {
			continue
		}
		sort.SliceStable(resource.Connections, func(i, j int) bool {
			return connectionPriority(resource.Connections[i]) < connectionPriority(resource.Connections[j])
		})
		server := model.PlexServerResource{
			ID: resource.ID, Name: firstNonEmpty(resource.Name, "Plex"), Owned: resource.Owned, AccessToken: resource.AccessToken,
		}
		for _, conn := range resource.Connections {
			if address := usableServerURL(conn.URI); address != "" && !slices.Contains(server.URLs, address) {
				server.URLs = append(server.URLs, address)
			}
		}
		if len(server.URLs) > 0 {
			servers = append(servers, server)
		}
	}
	return servers, nil
}

// ConnectServer validates a discovered endpoint against the selected server before prefilling it.
func (c *Client) ConnectServer(ctx context.Context, src model.MediaSource, server model.PlexServerResource) (model.MediaSource, error) {
	if server.ID == "" || strings.TrimSpace(server.AccessToken) == "" {
		return model.MediaSource{}, errors.New("Plex 服务器凭据不完整")
	}
	addresses := slices.Clone(server.URLs)
	if preferred := usableServerURL(src.URL); preferred != "" {
		// Prefer a user-entered address only when this server advertised it.
		for i, address := range addresses {
			if usableServerURL(address) == preferred {
				addresses[0], addresses[i] = addresses[i], addresses[0]
				break
			}
		}
	}
	for _, address := range addresses {
		if ctx.Err() != nil {
			break
		}
		address = usableServerURL(address)
		if address == "" {
			continue
		}
		candidate := src
		candidate.Type, candidate.URL, candidate.Token = model.SourcePlex, address, server.AccessToken
		attempt, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := c.Authenticate(attempt, &candidate)
		if err == nil && candidate.UserID == server.ID {
			// A reachable server is not enough; the credential must also grant library access.
			_, err = c.listSections(attempt, candidate)
			if err == nil {
				candidate.PlexAvatarURL = NormalizeAccountAvatarURL(server.AvatarURL)
				cancel()
				return candidate, nil
			}
		}
		cancel()
	}
	return model.MediaSource{}, errors.New("无法连接所选 Plex 服务器或验证媒体库访问权限")
}
