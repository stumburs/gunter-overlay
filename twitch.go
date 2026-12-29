package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type UserResponse struct {
	Data []struct {
		ID          string `json:"id"`
		Login       string `json:"login"`
		DisplayName string `json:"display_name"`
	} `json:"data"`
}

type EventSubResponse struct {
	Data []struct {
		ID        string `json:"id"`
		Status    string `json:"status"`
		Transport struct {
			Method    string `json:"method"`
			SessionID string `json:"session_id"`
		} `json:"transport"`
	} `json:"data"`
}

type EventSubWSMessage struct {
	Metadata struct {
		MessageID   string `json:"message_id"`
		MessageType string `json:"message_type"`
		Topic       string `json:"topic"`
	} `json:"metadata"`
	Payload json.RawMessage `json:"payload"`
}

type SessionWelcomePayload struct {
	Session struct {
		ID                      string `json:"id"`
		KeepaliveTimeoutSeconds int    `json:"keepalive_timeout_seconds"`
	} `json:"session"`
}

type NotificationPayload struct {
	Subscription struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	} `json:"subscription"`
	Event json.RawMessage `json:"event"`
}

type ChannelPointsEvent struct {
	UserName string `json:"user_name"`
	Reward   struct {
		Title string `json:"title"`
	} `json:"reward"`
}

type EventSubManager struct {
	cfg            *Config
	auth           *AuthManager
	broadcasterID  string
	subscriptionID string
	mu             sync.Mutex

	onLog    func(string)
	onRedeem func(userName, rewardTitle string)
	onStatus func(string)
}

func NewEventSubManager(cfg *Config, auth *AuthManager) *EventSubManager {
	return &EventSubManager{cfg: cfg, auth: auth}
}

func (e *EventSubManager) SetCallbacks(onLog func(string), onRedeem func(string, string), onStatus func(string)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.onLog = onLog
	e.onRedeem = onRedeem
	e.onStatus = onStatus
}

func (e *EventSubManager) log(msg string) {
	e.mu.Lock()
	cb := e.onLog
	e.mu.Unlock()
	if cb != nil {
		cb(msg)
	}
}

func (e *EventSubManager) notifyRedeem(user, reward string) {
	e.mu.Lock()
	cb := e.onRedeem
	e.mu.Unlock()
	if cb != nil {
		cb(user, reward)
	}
}

func (e *EventSubManager) notifyStatus(status string) {
	e.mu.Lock()
	cb := e.onStatus
	e.mu.Unlock()
	if cb != nil {
		cb(status)
	}
}

func (e *EventSubManager) GetBroadcasterID(ctx context.Context) (string, error) {
	if err := e.auth.EnsureToken(ctx); err != nil {
		return "", err
	}

	e.mu.Lock()
	channel := e.cfg.TargetChannel
	accessToken := e.cfg.AccessToken
	clientID := e.cfg.ClientID
	e.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, "GET", "https://api.twitch.tv/helix/users?login="+channel, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Client-Id", clientID)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("get user failed (%d): %s", resp.StatusCode, string(body))
	}

	var userResp UserResponse
	if err := json.Unmarshal(body, &userResp); err != nil {
		return "", err
	}

	if len(userResp.Data) == 0 {
		return "", fmt.Errorf("user not found: %s", channel)
	}

	return userResp.Data[0].ID, nil
}

func (e *EventSubManager) CreateEventSubSubscription(ctx context.Context, sessionID string) error {
	if err := e.auth.EnsureToken(ctx); err != nil {
		return err
	}

	e.mu.Lock()
	broadcasterID := e.broadcasterID
	accessToken := e.cfg.AccessToken
	clientID := e.cfg.ClientID
	e.mu.Unlock()

	payload := map[string]interface{}{
		"type":    "channel.channel_points_custom_reward_redemption.add",
		"version": "1",
		"condition": map[string]string{
			"broadcaster_user_id": broadcasterID,
		},
		"transport": map[string]string{
			"method":     "websocket",
			"session_id": sessionID,
		},
	}

	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, "POST", "https://api.twitch.tv/helix/eventsub/subscriptions", strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Client-Id", clientID)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 && resp.StatusCode != 202 {
		return fmt.Errorf("create subscription failed (%d): %s", resp.StatusCode, string(respBody))
	}

	var subResp EventSubResponse
	if err := json.Unmarshal(respBody, &subResp); err != nil {
		return fmt.Errorf("failed to parse subscription response: %w", err)
	}

	if len(subResp.Data) == 0 {
		return fmt.Errorf("no subscription data returned")
	}

	e.mu.Lock()
	e.subscriptionID = subResp.Data[0].ID
	e.mu.Unlock()

	e.log(fmt.Sprintf("EventSub subscription created (ID: %s)", subResp.Data[0].ID))
	return nil
}

func (e *EventSubManager) CleanupSubscription() {
	e.deleteOldSubscription(context.Background())
}

func (e *EventSubManager) deleteOldSubscription(ctx context.Context) error {
	e.mu.Lock()
	subscriptionID := e.subscriptionID
	accessToken := e.cfg.AccessToken
	clientID := e.cfg.ClientID
	e.subscriptionID = ""
	e.mu.Unlock()

	if subscriptionID == "" || accessToken == "" || clientID == "" {
		return nil
	}

	req, err := http.NewRequestWithContext(ctx, "DELETE", "https://api.twitch.tv/helix/eventsub/subscriptions?id="+subscriptionID, nil)
	if err != nil {
		return fmt.Errorf("failed to create delete request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Client-Id", clientID)

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to delete subscription: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == 204 || resp.StatusCode == 200 {
		e.log(fmt.Sprintf("EventSub subscription deleted (ID: %s)", subscriptionID))
		return nil
	}

	body, _ := io.ReadAll(resp.Body)
	return fmt.Errorf("failed to delete subscription (%d): %s", resp.StatusCode, string(body))
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (e *EventSubManager) Run(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}

		e.mu.Lock()
		clientID := e.cfg.ClientID
		e.mu.Unlock()

		if clientID == "" {
			if !sleepContext(ctx, 2*time.Second) {
				return
			}
			continue
		}

		if err := e.auth.EnsureToken(ctx); err != nil {
			if !e.auth.IsAuthenticated() {
				// Signed out or not authenticated yet; wait quietly for auth.
				if !sleepContext(ctx, 2*time.Second) {
					return
				}
				continue
			}
			e.log(fmt.Sprintf("Auth error: %v, retrying in 5s...", err))
			if !sleepContext(ctx, 5*time.Second) {
				return
			}
			continue
		}

		// Resolve broadcaster ID
		broadcasterID, err := e.GetBroadcasterID(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			e.log(fmt.Sprintf("Failed to get broadcaster ID: %v, retrying in 5s...", err))
			if !sleepContext(ctx, 5*time.Second) {
				return
			}
			continue
		}
		e.mu.Lock()
		e.broadcasterID = broadcasterID
		e.mu.Unlock()
		e.log(fmt.Sprintf("Broadcaster ID: %s", broadcasterID))

		e.notifyStatus("EventSub: Connecting...")
		e.log("Connecting to EventSub WebSocket...")
		c, _, err := websocket.DefaultDialer.Dial("wss://eventsub.wss.twitch.tv/ws?keepalive_timeout_seconds=60", nil)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			e.notifyStatus("EventSub: Connection failed, retrying...")
			e.log(fmt.Sprintf("WebSocket dial failed: %v, retrying in 5s...", err))
			if !sleepContext(ctx, 5*time.Second) {
				return
			}
			continue
		}

		e.log("EventSub WebSocket connected")
		sessionEstablished := e.handleWSConnection(ctx, c)
		_ = c.Close()
		if ctx.Err() != nil {
			return
		}

		if !sessionEstablished {
			e.notifyStatus("EventSub: Session failed, reconnecting...")
			e.log("Session not established, reconnecting in 5s...")
			if !sleepContext(ctx, 5*time.Second) {
				return
			}
			continue
		}

		e.notifyStatus("EventSub: Disconnected, reconnecting...")
		e.log("WebSocket disconnected, reconnecting in 3s...")
		if !sleepContext(ctx, 3*time.Second) {
			return
		}
	}
}

func (e *EventSubManager) handleWSConnection(ctx context.Context, c *websocket.Conn) bool {
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = c.Close()
		case <-done:
		}
	}()

	c.SetReadDeadline(time.Now().Add(90 * time.Second))

	for {
		_, message, err := c.ReadMessage()
		if err != nil {
			if ctx.Err() == nil {
				e.log(fmt.Sprintf("WebSocket read error: %v", err))
			}
			return false
		}
		if ctx.Err() != nil {
			return false
		}

		c.SetReadDeadline(time.Now().Add(90 * time.Second))

		var msg EventSubWSMessage
		if err := json.Unmarshal(message, &msg); err != nil {
			e.log(fmt.Sprintf("Failed to parse WS message: %v", err))
			continue
		}

		switch msg.Metadata.MessageType {
		case "session_welcome":
			var payload SessionWelcomePayload
			if err := json.Unmarshal(msg.Payload, &payload); err != nil {
				e.log(fmt.Sprintf("Failed to parse session_welcome: %v", err))
				return false
			}
			e.log(fmt.Sprintf("EventSub session established (ID: %s)", payload.Session.ID))

			if err := e.deleteOldSubscription(ctx); err != nil {
				e.log(fmt.Sprintf("Failed to delete old subscription: %v", err))
			}

			if err := e.CreateEventSubSubscription(ctx, payload.Session.ID); err != nil {
				e.log(fmt.Sprintf("Failed to create EventSub subscription: %v", err))
				e.notifyStatus("EventSub: Subscription failed")
				return false
			}

			e.notifyStatus("EventSub: Connected")

		case "notification":
			var payload NotificationPayload
			if err := json.Unmarshal(msg.Payload, &payload); err != nil {
				e.log(fmt.Sprintf("Failed to parse notification: %v", err))
				continue
			}

			if payload.Subscription.Type == "channel.channel_points_custom_reward_redemption.add" {
				var event ChannelPointsEvent
				if err := json.Unmarshal(payload.Event, &event); err != nil {
					e.log(fmt.Sprintf("Failed to parse channel points event: %v", err))
					continue
				}

				e.mu.Lock()
				redeemName := e.cfg.RedeemName
				e.mu.Unlock()

				if strings.EqualFold(event.Reward.Title, redeemName) {
					e.log(fmt.Sprintf("Redeem triggered by %s: %s", event.UserName, event.Reward.Title))
					e.notifyRedeem(event.UserName, event.Reward.Title)
				}
			}

		case "session_keepalive":

		case "session_reconnect":
			e.log("EventSub session reconnect requested")
			return true

		case "revocation":
			e.log("EventSub subscription revoked")
			return false

		default:
			e.log(fmt.Sprintf("Unknown WS message type: %s", msg.Metadata.MessageType))
		}
	}
}
