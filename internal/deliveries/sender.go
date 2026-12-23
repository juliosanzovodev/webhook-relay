package deliveries

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Resolver interface {
	LookupIPAddr(context.Context, string) ([]net.IPAddr, error)
}

type Sender struct {
	Resolver Resolver
	dial     func(context.Context, string, string) (net.Conn, error)
	rootCAs  *x509.CertPool
}

func (s Sender) Send(ctx context.Context, job Job) (*int, error) {
	target, err := url.Parse(job.URL)
	if err != nil || target.Scheme != "https" || target.Hostname() == "" || target.User != nil {
		return nil, errors.New("invalid destination URL")
	}
	resolver := s.Resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	transport := &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
		TLSClientConfig:   &tls.Config{RootCAs: s.rootCAs, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			ips, err := resolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, errors.New("destination has no IP address")
			}
			for _, ip := range ips {
				address, ok := netip.AddrFromSlice(ip.IP)
				if !ok || !publicIP(address.Unmap()) {
					return nil, errors.New("destination resolves to a non-public IP")
				}
			}
			dialer := &net.Dialer{Timeout: 5 * time.Second}
			dial := dialer.DialContext
			if s.dial != nil {
				dial = s.dial
			}
			return dial(ctx, "tcp", net.JoinHostPort(ips[0].IP.String(), port))
		},
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	payload, err := json.Marshal(struct {
		ID   string          `json:"id"`
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}{job.Delivery.EventID, job.EventType, job.EventData})
	if err != nil {
		return nil, err
	}
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, job.URL, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Webhook-Event-ID", job.Delivery.EventID)
	request.Header.Set("X-Webhook-Delivery-ID", job.Delivery.ID)
	request.Header.Set("X-Webhook-Timestamp", timestamp)
	request.Header.Set("X-Webhook-Signature", signature(job.Secret, timestamp, payload))
	response, err := client.Do(request)
	if err != nil {
		return nil, sanitizeSendError(err)
	}
	defer response.Body.Close()
	status := response.StatusCode
	return &status, nil
}

func signature(secret, timestamp string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(timestamp + "."))
	_, _ = mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func publicIP(ip netip.Addr) bool {
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	blocked := []string{"0.0.0.0/8", "100.64.0.0/10", "169.254.0.0/16", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4", "2001:db8::/32", "2001::/32", "2002::/16", "64:ff9b::/96", "64:ff9b:1::/48"}
	for _, raw := range blocked {
		prefix := netip.MustParsePrefix(raw)
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func sanitizeSendError(err error) error {
	message := err.Error()
	if strings.Contains(message, "non-public IP") {
		return errors.New("destination resolves to a non-public IP")
	}
	if strings.Contains(message, "no IP address") {
		return errors.New("destination has no IP address")
	}
	if strings.Contains(message, "certificate") || strings.Contains(message, "tls:") {
		return errors.New("TLS validation failed")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("delivery timed out")
	}
	return fmt.Errorf("HTTP delivery failed: %T", err)
}
