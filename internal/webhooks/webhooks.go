package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

const (
	EventPostPublished = "post.published"
	EventPostUpdated   = "post.updated"
	EventPostDeleted   = "post.deleted"
	EventPagePublished = "page.published"
	EventPageUpdated   = "page.updated"
	EventPageDeleted   = "page.deleted"
	EventTest          = "webhook.test"
)

var (
	ErrInvalidWebhook = errors.New("invalid webhook configuration")
	ErrNotFound       = errors.New("webhook not found")

	// AllowPrivateTargetsForTest permits loopback/private targets during automated tests.
	AllowPrivateTargetsForTest = false
)

var supportedEvents = map[string]bool{
	"*":                true,
	EventPostPublished: true,
	EventPostUpdated:   true,
	EventPostDeleted:   true,
	EventPagePublished: true,
	EventPageUpdated:   true,
	EventPageDeleted:   true,
}

type Webhook struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	URL             string `json:"url"`
	Secret          string `json:"-"`
	HasSecret       bool   `json:"has_secret"`
	Events          string `json:"events"`
	Active          bool   `json:"active"`
	LastStatus      int    `json:"last_status"`
	LastError       string `json:"last_error,omitempty"`
	LastTriggeredAt string `json:"last_triggered_at,omitempty"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

func Create(ctx context.Context, db *sql.DB, name, rawURL, secret, events string) (Webhook, error) {
	name = strings.TrimSpace(name)
	if len([]rune(name)) < 2 || len([]rune(name)) > 80 {
		return Webhook{}, fmt.Errorf("%w: name must be between 2 and 80 characters", ErrInvalidWebhook)
	}
	parsed, err := ValidateTargetURL(rawURL, AllowPrivateTargetsForTest)
	if err != nil {
		return Webhook{}, err
	}
	normalizedEvents, err := normalizeEvents(events)
	if err != nil {
		return Webhook{}, err
	}
	secret = strings.TrimSpace(secret)
	if len(secret) > 256 {
		return Webhook{}, fmt.Errorf("%w: secret is too long", ErrInvalidWebhook)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := db.ExecContext(ctx, `
		INSERT INTO webhooks (name, url, secret, events, active, created_at, updated_at)
		VALUES (?, ?, ?, ?, 1, ?, ?)
	`, name, parsed.String(), secret, normalizedEvents, now, now)
	if err != nil {
		return Webhook{}, fmt.Errorf("create webhook: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Webhook{}, fmt.Errorf("load webhook ID: %w", err)
	}
	return Webhook{
		ID:        id,
		Name:      name,
		URL:       parsed.String(),
		Secret:    secret,
		HasSecret: secret != "",
		Events:    normalizedEvents,
		Active:    true,
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

func List(ctx context.Context, db *sql.DB) ([]Webhook, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT id, name, url, secret, events, active, last_status, last_error, last_triggered_at, created_at, updated_at
		FROM webhooks
		ORDER BY id DESC
	`)
	if err != nil {
		return nil, fmt.Errorf("list webhooks: %w", err)
	}
	defer rows.Close()
	var list []Webhook
	for rows.Next() {
		var w Webhook
		var active int
		if err := rows.Scan(
			&w.ID, &w.Name, &w.URL, &w.Secret, &w.Events, &active,
			&w.LastStatus, &w.LastError, &w.LastTriggeredAt, &w.CreatedAt, &w.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan webhook: %w", err)
		}
		w.Active = active != 0
		w.HasSecret = w.Secret != ""
		list = append(list, w)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read webhooks: %w", err)
	}
	return list, nil
}

func Get(ctx context.Context, db *sql.DB, id int64) (Webhook, error) {
	if id <= 0 {
		return Webhook{}, ErrNotFound
	}
	var w Webhook
	var active int
	err := db.QueryRowContext(ctx, `
		SELECT id, name, url, secret, events, active, last_status, last_error, last_triggered_at, created_at, updated_at
		FROM webhooks
		WHERE id = ?
	`, id).Scan(
		&w.ID, &w.Name, &w.URL, &w.Secret, &w.Events, &active,
		&w.LastStatus, &w.LastError, &w.LastTriggeredAt, &w.CreatedAt, &w.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Webhook{}, ErrNotFound
	}
	if err != nil {
		return Webhook{}, fmt.Errorf("get webhook: %w", err)
	}
	w.Active = active != 0
	w.HasSecret = w.Secret != ""
	return w, nil
}

// SendTest delivers a synthetic webhook.test payload to a single webhook and records its delivery status.
func SendTest(ctx context.Context, db *sql.DB, id int64) (int, error) {
	hook, err := Get(ctx, db, id)
	if err != nil {
		return 0, err
	}
	payload, err := json.Marshal(map[string]any{
		"event":        EventTest,
		"triggered_at": time.Now().UTC().Format(time.RFC3339),
		"data": map[string]any{
			"webhook_id": hook.ID,
			"name":       hook.Name,
			"test":       true,
			"message":    "Go Content Go! test webhook delivery",
		},
	})
	if err != nil {
		return 0, fmt.Errorf("marshal test webhook payload: %w", err)
	}
	status, sendErr := deliverOnce(ctx, hook, EventTest, payload)
	errMsg := ""
	if sendErr != nil {
		errMsg = sendErr.Error()
		if len(errMsg) > 300 {
			errMsg = errMsg[:300]
		}
		slog.Warn("test webhook delivery failed", "webhook_id", hook.ID, "status", status, "error", sendErr)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, _ = db.ExecContext(ctx, `
		UPDATE webhooks
		SET last_status = ?, last_error = ?, last_triggered_at = ?, updated_at = ?
		WHERE id = ?
	`, status, errMsg, now, now, hook.ID)
	return status, sendErr
}

func Toggle(ctx context.Context, db *sql.DB, id int64) error {
	if id <= 0 {
		return ErrNotFound
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := db.ExecContext(ctx, `
		UPDATE webhooks
		SET active = CASE WHEN active = 1 THEN 0 ELSE 1 END, updated_at = ?
		WHERE id = ?
	`, now, id)
	if err != nil {
		return fmt.Errorf("toggle webhook: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("check toggle webhook: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func Delete(ctx context.Context, db *sql.DB, id int64) error {
	if id <= 0 {
		return ErrNotFound
	}
	res, err := db.ExecContext(ctx, `DELETE FROM webhooks WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete webhook: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("check delete webhook: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func ActiveForEvent(ctx context.Context, db *sql.DB, event string) ([]Webhook, error) {
	all, err := List(ctx, db)
	if err != nil {
		return nil, err
	}
	var matching []Webhook
	for _, w := range all {
		if !w.Active {
			continue
		}
		if matchesEvent(w.Events, event) {
			matching = append(matching, w)
		}
	}
	return matching, nil
}

func Dispatch(ctx context.Context, db *sql.DB, event string, data map[string]any) {
	hooks, err := ActiveForEvent(ctx, db, event)
	if err != nil {
		slog.Warn("load webhooks for dispatch", "event", event, "error", err)
		return
	}
	if len(hooks) == 0 {
		return
	}
	payload, err := json.Marshal(map[string]any{
		"event":        event,
		"triggered_at": time.Now().UTC().Format(time.RFC3339),
		"data":         data,
	})
	if err != nil {
		slog.Warn("marshal webhook payload", "event", event, "error", err)
		return
	}
	for _, hook := range hooks {
		status, sendErr := deliverWithRetry(ctx, hook, event, payload)
		errMsg := ""
		if sendErr != nil {
			errMsg = sendErr.Error()
			if len(errMsg) > 300 {
				errMsg = errMsg[:300]
			}
			slog.Warn("content webhook delivery failed", "webhook_id", hook.ID, "event", event, "status", status, "error", sendErr)
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		_, _ = db.ExecContext(ctx, `
			UPDATE webhooks
			SET last_status = ?, last_error = ?, last_triggered_at = ?, updated_at = ?
			WHERE id = ?
		`, status, errMsg, now, now, hook.ID)
	}
}

// SignPayload returns the X-GCG-Signature header value ("sha256=<hex>") for a payload and secret.
func SignPayload(secret string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func deliverWithRetry(ctx context.Context, hook Webhook, event string, payload []byte) (int, error) {
	status, err := deliverOnce(ctx, hook, event, payload)
	if err == nil || (status >= 400 && status < 500) {
		return status, err
	}
	select {
	case <-ctx.Done():
		return status, ctx.Err()
	case <-time.After(200 * time.Millisecond):
	}
	return deliverOnce(ctx, hook, event, payload)
}

func deliverOnce(ctx context.Context, hook Webhook, event string, payload []byte) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook.URL, bytes.NewReader(payload))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "GoContentGo-Webhook/3.0")
	req.Header.Set("X-GCG-Event", event)
	req.Header.Set("X-GCG-Delivery", newDeliveryID())
	if hook.Secret != "" {
		req.Header.Set("X-GCG-Signature", SignPayload(hook.Secret, payload))
	}

	client, transport := safeHTTPClient(AllowPrivateTargetsForTest)
	defer transport.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 400 {
		return resp.StatusCode, fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return resp.StatusCode, nil
}

func newDeliveryID() string {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(raw)
}

func normalizeEvents(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "*" {
		return "*", nil
	}
	seen := make(map[string]bool)
	var out []string
	for _, part := range strings.Split(raw, ",") {
		ev := strings.TrimSpace(strings.ToLower(part))
		if ev == "" {
			continue
		}
		if !supportedEvents[ev] {
			return "", fmt.Errorf("%w: unsupported event %q", ErrInvalidWebhook, ev)
		}
		if ev == "*" {
			return "*", nil
		}
		if !seen[ev] {
			seen[ev] = true
			out = append(out, ev)
		}
	}
	if len(out) == 0 {
		return "*", nil
	}
	return strings.Join(out, ","), nil
}

func matchesEvent(configured, event string) bool {
	if configured == "*" || configured == "" {
		return true
	}
	for _, part := range strings.Split(configured, ",") {
		if strings.TrimSpace(part) == event {
			return true
		}
	}
	return false
}

var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001:db8::/32"),
}

// ValidateTargetURL checks that a webhook URL uses http/https and does not point to a blocked private/local host.
func ValidateTargetURL(rawURL string, allowPrivate bool) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
		return nil, fmt.Errorf("%w: URL must be http or https", ErrInvalidWebhook)
	}
	if !allowPrivate {
		host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(parsed.Hostname())), ".")
		if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
			return nil, fmt.Errorf("%w: local or private webhook host is blocked", ErrInvalidWebhook)
		}
		if ip, err := netip.ParseAddr(host); err == nil && IsBlockedIP(ip) {
			return nil, fmt.Errorf("%w: webhook target IP %s is blocked", ErrInvalidWebhook, ip.String())
		}
	}
	return parsed, nil
}

// SafeHTTPClient returns an HTTP client with SSRF IP filtering and redirects disabled.
func SafeHTTPClient(allowPrivate bool) (*http.Client, *http.Transport) {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, errors.New("webhook host resolved to no IP addresses")
			}
			for _, ip := range ips {
				if !allowPrivate && IsBlockedIP(ip) {
					return nil, fmt.Errorf("webhook target IP %s is blocked", ip.String())
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
		},
	}
	client := &http.Client{
		Timeout:   5 * time.Second,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return client, transport
}

func safeHTTPClient(allowPrivate bool) (*http.Client, *http.Transport) {
	return SafeHTTPClient(allowPrivate)
}

// IsBlockedIP reports whether ip belongs to a loopback, private, link-local, or reserved range.
func IsBlockedIP(ip netip.Addr) bool {
	if !ip.IsValid() {
		return true
	}
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return true
	}
	for _, prefix := range blockedPrefixes {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}
