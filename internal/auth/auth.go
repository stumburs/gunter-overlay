package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"gunter-overlay/internal/config"
)

type DeviceAuthResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
}

type Status int

const (
	StatusIdle Status = iota
	StatusAuthenticating
	StatusAuthenticated
	StatusError
)

type Manager struct {
	cfg            *config.Config
	tokenExpiresAt time.Time
	mu             sync.Mutex

	onStatusChange func(Status, string)
	onUserCode     func(uri, code string)
}

func NewManager(cfg *config.Config) *Manager {
	return &Manager{cfg: cfg}
}

func (a *Manager) SetCallbacks(onStatus func(Status, string), onCode func(uri, code string)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.onStatusChange = onStatus
	a.onUserCode = onCode
}

func (a *Manager) notifyStatus(status Status, msg string) {
	a.mu.Lock()
	cb := a.onStatusChange
	a.mu.Unlock()
	if cb != nil {
		cb(status, msg)
	}
}

func (a *Manager) notifyUserCode(uri, code string) {
	a.mu.Lock()
	cb := a.onUserCode
	a.mu.Unlock()
	if cb != nil {
		cb(uri, code)
	}
}

func (a *Manager) IsAuthenticated() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg.AccessToken != ""
}

func (a *Manager) RunDeviceAuthFlow(ctx context.Context) error {
	if a.cfg.ClientID == "" {
		a.notifyStatus(StatusError, "Client ID is required")
		return fmt.Errorf("client ID is required")
	}

	a.notifyStatus(StatusAuthenticating, "Requesting device code...")

	data := url.Values{}
	data.Set("client_id", a.cfg.ClientID)
	data.Set("scope", "channel:read:redemptions user:read:email")

	req, err := http.NewRequestWithContext(ctx, "POST", "https://id.twitch.tv/oauth2/device", strings.NewReader(data.Encode()))
	if err != nil {
		a.notifyStatus(StatusError, "Failed to create request")
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		a.notifyStatus(StatusError, "Failed to request device code")
		return err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		msg := fmt.Sprintf("Device auth request failed (%d)", resp.StatusCode)
		a.notifyStatus(StatusError, msg)
		return fmt.Errorf("%s: %s", msg, string(body))
	}

	var deviceResp DeviceAuthResponse
	if err := json.Unmarshal(body, &deviceResp); err != nil {
		a.notifyStatus(StatusError, "Failed to parse device code response")
		return err
	}

	a.notifyUserCode(deviceResp.VerificationURI, deviceResp.UserCode)
	a.notifyStatus(StatusAuthenticating, "Waiting for authorization...")

	interval := deviceResp.Interval
	if interval < 5 {
		interval = 5
	}

	deadline := time.Now().Add(time.Duration(deviceResp.ExpiresIn) * time.Second)
	pollClient := &http.Client{Timeout: 10 * time.Second}

	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			a.notifyStatus(StatusIdle, "Authentication cancelled")
			return ctx.Err()
		case <-time.After(time.Duration(interval) * time.Second):
		}

		pollData := url.Values{}
		pollData.Set("client_id", a.cfg.ClientID)
		pollData.Set("grant_type", "urn:ietf:params:oauth:grant-type:device_code")
		pollData.Set("device_code", deviceResp.DeviceCode)

		pollReq, err := http.NewRequestWithContext(ctx, "POST", "https://id.twitch.tv/oauth2/token", strings.NewReader(pollData.Encode()))
		if err != nil {
			a.notifyStatus(StatusError, "Failed to create poll request")
			return err
		}
		pollReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		pollResp, err := pollClient.Do(pollReq)
		if err != nil {
			if ctx.Err() != nil {
				a.notifyStatus(StatusIdle, "Authentication cancelled")
				return ctx.Err()
			}
			// Transient network failure: keep polling until the code expires.
			continue
		}

		pollBody, _ := io.ReadAll(pollResp.Body)
		pollResp.Body.Close()

		if pollResp.StatusCode == 200 {
			var tokenResp TokenResponse
			if err := json.Unmarshal(pollBody, &tokenResp); err != nil {
				a.notifyStatus(StatusError, "Failed to parse token response")
				return err
			}

			a.mu.Lock()
			a.cfg.AccessToken = tokenResp.AccessToken
			a.cfg.RefreshToken = tokenResp.RefreshToken
			a.tokenExpiresAt = time.Now().Add(time.Duration(tokenResp.ExpiresIn) * time.Second)
			a.mu.Unlock()

			if err := config.Save(*a.cfg); err != nil {
				a.notifyStatus(StatusError, "Authenticated but failed to save config")
			} else {
				a.notifyStatus(StatusAuthenticated, "Authenticated successfully!")
			}
			return nil
		}

		var errResp struct {
			Status  int    `json:"status"`
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(pollBody, &errResp)

		// Twitch's device flow puts the error code in "message" (e.g.
		// {"status":400,"message":"authorization_pending"}), while other
		// endpoints use "error". Accept either.
		errCode := strings.ToLower(strings.TrimSpace(errResp.Error))
		if errCode == "" {
			errCode = strings.ToLower(strings.TrimSpace(errResp.Message))
		}

		switch errCode {
		case "authorization_pending":
			continue
		case "authorization_denied", "access_denied":
			a.notifyStatus(StatusError, "Authorization denied by user")
			return fmt.Errorf("authorization denied by user")
		case "expired_token":
			a.notifyStatus(StatusError, "Device code expired, please try again")
			return fmt.Errorf("device code expired")
		case "slow_down":
			interval += 5
		default:
			detail := errResp.Message
			if detail == "" {
				detail = errResp.Error
			}
			if detail == "" {
				detail = strings.TrimSpace(string(pollBody))
			}
			if detail == "" {
				detail = "unknown error"
			}
			a.notifyStatus(StatusError, "Unexpected error: "+detail)
			return fmt.Errorf("unexpected error during device auth (HTTP %d): %s", pollResp.StatusCode, detail)
		}
	}

	a.notifyStatus(StatusError, "Authentication timed out")
	return fmt.Errorf("device auth timed out")
}

func (a *Manager) RefreshAccessToken(ctx context.Context) error {
	a.mu.Lock()
	clientID := a.cfg.ClientID
	refreshToken := a.cfg.RefreshToken
	a.mu.Unlock()

	if clientID == "" || refreshToken == "" {
		return fmt.Errorf("no refresh token available")
	}

	data := url.Values{}
	data.Set("client_id", clientID)
	data.Set("grant_type", "refresh_token")
	data.Set("refresh_token", refreshToken)

	req, err := http.NewRequestWithContext(ctx, "POST", "https://id.twitch.tv/oauth2/token", strings.NewReader(data.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return fmt.Errorf("token refresh failed (%d): %s", resp.StatusCode, string(body))
	}

	var tokenResp TokenResponse
	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return err
	}

	a.mu.Lock()
	a.cfg.AccessToken = tokenResp.AccessToken
	a.cfg.RefreshToken = tokenResp.RefreshToken
	a.tokenExpiresAt = time.Now().Add(time.Duration(tokenResp.ExpiresIn) * time.Second)
	a.mu.Unlock()

	return config.Save(*a.cfg)
}

func (a *Manager) EnsureToken(ctx context.Context) error {
	a.mu.Lock()
	expiresAt := a.tokenExpiresAt
	accessToken := a.cfg.AccessToken
	a.mu.Unlock()

	if accessToken == "" {
		return fmt.Errorf("not authenticated")
	}

	if !expiresAt.IsZero() && time.Now().Add(5*time.Minute).Before(expiresAt) {
		return nil
	}

	return a.RefreshAccessToken(ctx)
}

func (a *Manager) SignOut() {
	a.mu.Lock()
	a.cfg.AccessToken = ""
	a.cfg.RefreshToken = ""
	a.tokenExpiresAt = time.Time{}
	_ = config.Save(*a.cfg)
	cb := a.onStatusChange
	a.mu.Unlock()
	if cb != nil {
		cb(StatusIdle, "Signed out")
	}
}
