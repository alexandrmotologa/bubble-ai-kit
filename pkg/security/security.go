package security

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const MaxRequestBodyBytes = 64 * 1024

// LookupIPFunc abstracts DNS resolution for anti-SSRF testing.
type LookupIPFunc func(ctx context.Context, host string) ([]net.IPAddr, error)

// VerifyAPIKey compares a caller token with the configured secret in constant time.
func VerifyAPIKey(provided, expected string) bool {
	if strings.TrimSpace(expected) == "" {
		return true
	}
	p := []byte(strings.TrimSpace(provided))
	e := []byte(strings.TrimSpace(expected))
	if len(p) != len(e) {
		return false
	}
	return subtle.ConstantTimeCompare(p, e) == 1
}

// SignHMAC computes a sha256=<hex> signature for Bubble Backend Workflow callbacks.
func SignHMAC(secret string, payload []byte) string {
	if strings.TrimSpace(secret) == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// ClientIP extracts the caller IP address safely from proxy headers or RemoteAddr.
func ClientIP(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		parts := strings.Split(xff, ",")
		if len(parts) > 0 {
			ip := strings.TrimSpace(parts[0])
			if ip != "" {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	if strings.TrimSpace(r.RemoteAddr) != "" {
		return strings.TrimSpace(r.RemoteAddr)
	}
	return "unknown"
}

// ValidateCallbackURL blocks non-HTTPS schemes, local hostnames, and private/metadata IP ranges.
func ValidateCallbackURL(ctx context.Context, rawURL string, lookup LookupIPFunc) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return errors.New("callbackUrl is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("invalid callbackUrl: %w", err)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return errors.New("callbackUrl must use https://")
	}
	if u.User != nil {
		return errors.New("callbackUrl must not embed userinfo credentials")
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return errors.New("callbackUrl must include a hostname")
	}
	if port := u.Port(); port != "" && port != "443" {
		return errors.New("callbackUrl may only target port 443")
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return fmt.Errorf("blocked local callback hostname %q", host)
	}

	if ip := net.ParseIP(host); ip != nil {
		if isBlockedIP(ip) {
			return fmt.Errorf("blocked private or metadata IP %s", ip.String())
		}
		return nil
	}

	if lookup == nil {
		lookup = net.DefaultResolver.LookupIPAddr
	}
	addrs, err := lookup(ctx, host)
	if err != nil || len(addrs) == 0 {
		return fmt.Errorf("failed to resolve callback host %q", host)
	}
	for _, addr := range addrs {
		if isBlockedIP(addr.IP) {
			return fmt.Errorf("callback host %q resolved to blocked IP %s", host, addr.IP.String())
		}
	}
	return nil
}

// SafeHTTPClient builds an HTTP client that prevents DNS rebinding at dial time and blocks SSRF redirects.
func SafeHTTPClient(timeout time.Duration, lookup LookupIPFunc) *http.Client {
	if timeout <= 0 {
		timeout = 6 * time.Second
	}
	dialer := &net.Dialer{Timeout: timeout}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			resolveFn := lookup
			if resolveFn == nil {
				resolveFn = net.DefaultResolver.LookupIPAddr
			}
			var ips []net.IPAddr
			if parsed := net.ParseIP(host); parsed != nil {
				ips = []net.IPAddr{{IP: parsed}}
			} else {
				ips, err = resolveFn(ctx, host)
				if err != nil || len(ips) == 0 {
					return nil, fmt.Errorf("failed to resolve callback host %q", host)
				}
			}
			for _, ipAddr := range ips {
				if isBlockedIP(ipAddr.IP) {
					return nil, fmt.Errorf("blocked private or metadata IP %s during dial", ipAddr.IP.String())
				}
			}
			// Dial the validated IP directly so DNS cannot rebind between check and connect.
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("callback exceeded maximum redirect hops")
			}
			if err := ValidateCallbackURL(req.Context(), req.URL.String(), lookup); err != nil {
				return fmt.Errorf("redirect blocked by anti-SSRF policy: %w", err)
			}
			return nil
		},
	}
}

func isBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	// Block carrier-grade NAT 100.64.0.0/10 and IPv4-mapped IPv6 variants.
	if v4 := ip.To4(); v4 != nil {
		if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
			return true
		}
		if v4[0] == 169 && v4[1] == 254 {
			return true
		}
	}
	return false
}
