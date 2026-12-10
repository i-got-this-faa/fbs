// Package gdrive manages FBS-owned binary objects in one private Google Drive folder.
package gdrive

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	driveAPI      = "https://www.googleapis.com/drive/v3/files"
	uploadAPI     = "https://www.googleapis.com/upload/drive/v3/files?uploadType=resumable&supportsAllDrives=true&keepRevisionForever=true&ignoreDefaultVisibility=true"
	tokenEndpoint = "https://oauth2.googleapis.com/token"
	requestLimit  = 30 * time.Second
)

var ErrNotFound = errors.New("file not found in Google Drive")

type Config struct {
	ClientID, ClientSecret, RefreshToken, FolderID string
}

type File struct {
	ID          string
	Size        int64
	MD5         string
	SHA256      string
	DownloadURL string
	RevisionID  string
}

type Client struct {
	config Config
	http   *http.Client
	mu     sync.Mutex
	token  string
	expiry time.Time
}

func New(config Config) (*Client, error) {
	if strings.TrimSpace(config.ClientID) == "" || strings.TrimSpace(config.ClientSecret) == "" || strings.TrimSpace(config.RefreshToken) == "" {
		return nil, errors.New("an OAuth client ID, client secret and refresh token are required for Google Drive")
	}
	if !IsFileID(config.FolderID) {
		return nil, errors.New("a valid Google Drive destination folder ID is required")
	}
	return &Client{config: config, http: &http.Client{CheckRedirect: checkRedirect}}, nil
}

func IsFileID(id string) bool {
	const allowed = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-"
	return id != "" && len(id) <= 256 && strings.Trim(id, allowed) == ""
}

func (c *Client) NewFileID(ctx context.Context) (string, error) {
	var result struct {
		IDs []string `json:"ids"`
	}
	if err := c.getJSON(ctx, driveAPI+"/generateIds?count=1&space=drive&type=files", &result); err != nil {
		return "", err
	}
	if len(result.IDs) != 1 || !IsFileID(result.IDs[0]) {
		return "", errors.New("invalid reserved file ID from Google Drive")
	}
	return result.IDs[0], nil
}

func (c *Client) StartUpload(ctx context.Context, id, name, contentType string, size int64, origin string) (string, error) {
	if !IsFileID(id) || name == "" || size < 0 || strings.HasPrefix(strings.ToLower(contentType), "application/vnd.google-apps.") {
		return "", errors.New("invalid Google Drive upload metadata")
	}
	if origin != "" {
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || origin != u.Scheme+"://"+u.Host {
			return "", errors.New("invalid Google Drive upload origin")
		}
	}
	meta, err := json.Marshal(struct {
		ID      string   `json:"id"`
		Name    string   `json:"name"`
		Parents []string `json:"parents"`
	}{ID: id, Name: name, Parents: []string{c.config.FolderID}})
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, requestLimit)
	defer cancel()
	req, err := c.driveRequest(ctx, http.MethodPost, uploadAPI, strings.NewReader(string(meta)))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Upload-Content-Type", contentType)
	req.Header.Set("X-Upload-Content-Length", strconv.FormatInt(size, 10))
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	res, err := c.do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", statusError(res.StatusCode)
	}
	location := res.Header.Get("Location")
	locationURL, err := parseHTTPSURL(location)
	if err != nil || !slices.Contains([]string{"www.googleapis.com", "upload.googleapis.com"}, locationURL.Host) ||
		locationURL.Path != "/upload/drive/v3/files" || locationURL.Query().Get("upload_id") == "" {
		return "", errors.New("invalid resumable upload URL from Google Drive")
	}
	return location, nil
}

func (c *Client) GetFile(ctx context.Context, id string) (File, error) {
	if !IsFileID(id) {
		return File{}, ErrNotFound
	}
	var result struct {
		ID          string   `json:"id"`
		Size        *string  `json:"size"`
		MD5         string   `json:"md5Checksum"`
		SHA256      string   `json:"sha256Checksum"`
		DownloadURL string   `json:"webContentLink"`
		RevisionID  string   `json:"headRevisionId"`
		Parents     []string `json:"parents"`
		Trashed     bool     `json:"trashed"`
		MIMEType    string   `json:"mimeType"`
	}
	uri := driveAPI + "/" + id + "?supportsAllDrives=true&fields=id,size,md5Checksum,sha256Checksum,webContentLink,headRevisionId,parents,trashed,mimeType"
	if err := c.getJSON(ctx, uri, &result); err != nil {
		return File{}, err
	}
	if result.ID != id || result.Trashed || !slices.Contains(result.Parents, c.config.FolderID) {
		return File{}, ErrNotFound
	}
	if result.Size == nil || strings.HasPrefix(result.MIMEType, "application/vnd.google-apps.") {
		return File{}, errors.New("expected a binary object from Google Drive")
	}
	size, err := strconv.ParseInt(*result.Size, 10, 64)
	if err != nil || size < 0 || !validChecksum(result.MD5, 16) || (result.SHA256 != "" && !validChecksum(result.SHA256, 32)) {
		return File{}, errors.New("invalid file integrity metadata from Google Drive")
	}
	if result.DownloadURL != "" {
		downloadURL, err := parseHTTPSURL(result.DownloadURL)
		if err != nil || !slices.Contains([]string{"drive.google.com", "drive.usercontent.google.com"}, downloadURL.Host) {
			return File{}, errors.New("invalid download URL from Google Drive")
		}
	}
	return File{ID: id, Size: size, MD5: strings.ToLower(result.MD5), SHA256: strings.ToLower(result.SHA256), DownloadURL: result.DownloadURL, RevisionID: result.RevisionID}, nil
}

func (c *Client) Delete(ctx context.Context, id string) error {
	if _, err := c.GetFile(ctx, id); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, requestLimit)
	defer cancel()
	req, err := c.driveRequest(ctx, http.MethodDelete, driveAPI+"/"+id+"?supportsAllDrives=true", nil)
	if err != nil {
		return err
	}
	res, err := c.do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNoContent || res.StatusCode == http.StatusNotFound {
		return nil
	}
	return statusError(res.StatusCode)
}

func (c *Client) getJSON(ctx context.Context, uri string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, requestLimit)
	defer cancel()
	req, err := c.driveRequest(ctx, http.MethodGet, uri, nil)
	if err != nil {
		return err
	}
	res, err := c.do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return statusError(res.StatusCode)
	}
	return decodeJSON(res.Body, out)
}

func (c *Client) driveRequest(ctx context.Context, method, uri string, body io.Reader) (*http.Request, error) {
	token, err := c.accessToken(ctx)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, uri, body)
	if err != nil {
		return nil, errors.New("build Google Drive API request")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return req, nil
}

func (c *Client) accessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && time.Until(c.expiry) > 30*time.Second {
		return c.token, nil
	}
	ctx, cancel := context.WithTimeout(ctx, requestLimit)
	defer cancel()
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {c.config.ClientID},
		"client_secret": {c.config.ClientSecret},
		"refresh_token": {c.config.RefreshToken},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", errors.New("build Google OAuth token request")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("refresh Google OAuth token: HTTP %d", res.StatusCode)
	}
	var token struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := decodeJSON(res.Body, &token); err != nil || token.AccessToken == "" || strings.ContainsAny(token.AccessToken, " \t\r\n") || token.ExpiresIn <= 0 || token.ExpiresIn > 86400 {
		return "", errors.New("invalid access token response from Google OAuth")
	}
	c.token = token.AccessToken
	c.expiry = time.Now().Add(time.Duration(token.ExpiresIn) * time.Second)
	return c.token, nil
}

func (c *Client) do(req *http.Request) (*http.Response, error) {
	res, err := c.http.Do(req)
	if err != nil {
		// Transport errors can include a signed upstream redirect URL.
		if ctxErr := req.Context().Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, errors.New("request to Google Drive failed")
	}
	return res, nil
}

func decodeJSON(body io.Reader, out any) error {
	if err := json.NewDecoder(io.LimitReader(body, 1<<20)).Decode(out); err != nil {
		return errors.New("invalid response data from Google Drive")
	}
	return nil
}

func statusError(status int) error {
	if status == http.StatusNotFound {
		return ErrNotFound
	}
	return fmt.Errorf("request to Google Drive API returned HTTP %d", status)
}

func validChecksum(value string, bytes int) bool {
	if len(value) != 2*bytes {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func parseHTTPSURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || u.Port() != "" {
		return nil, errors.New("expected a private HTTPS endpoint")
	}
	return u, nil
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > 3 || via[0].Method != http.MethodGet || via[0].URL.Query().Get("alt") != "media" {
		return http.ErrUseLastResponse
	}
	u, err := parseHTTPSURL(req.URL.String())
	if err != nil || (u.Host != "www.googleapis.com" && u.Host != "drive.google.com" && u.Host != "drive.usercontent.google.com" && !strings.HasSuffix(u.Host, ".googleusercontent.com")) {
		return http.ErrUseLastResponse
	}
	if u.Host != via[0].URL.Host {
		req.Header.Del("Authorization")
	}
	return nil
}
