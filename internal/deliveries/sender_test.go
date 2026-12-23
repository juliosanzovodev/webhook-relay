package deliveries

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

type fixedResolver struct{ ips []net.IPAddr }

func (r fixedResolver) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) { return r.ips, nil }

func TestPublicIP(t *testing.T) {
	for _, raw := range []string{"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.100.100.100", "::1", "fc00::1", "fe80::1", "192.0.2.1"} {
		if publicIP(netip.MustParseAddr(raw)) {
			t.Errorf("accepted %s", raw)
		}
	}
	for _, raw := range []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"} {
		if !publicIP(netip.MustParseAddr(raw)) {
			t.Errorf("rejected %s", raw)
		}
	}
}

func TestSignatureCoversTimestampAndExactBody(t *testing.T) {
	body := []byte(`{"id":"e1","type":"a","data":{}}`)
	got := signature("secret", "123", body)
	encoded, err := hex.DecodeString(strings.TrimPrefix(got, "sha256="))
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte("secret"))
	_, _ = mac.Write(append([]byte("123."), body...))
	if !hmac.Equal(encoded, mac.Sum(nil)) {
		t.Fatal("signature does not match expected HMAC")
	}
	if signature("secret", "124", body) == got || signature("secret", "123", []byte(`{}`)) == got {
		t.Fatal("signature did not cover timestamp and body")
	}
}

func TestSenderRejectsPrivateDestinationBeforeDial(t *testing.T) {
	job := Job{Delivery: Delivery{ID: "d1", EventID: "e1"}, EventType: "a", EventData: []byte(`{}`), URL: "https://example.com/hook", Secret: "secret"}
	sender := Sender{Resolver: fixedResolver{ips: []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}}}
	status, err := sender.Send(context.Background(), job)
	if status != nil || err == nil || err.Error() != "destination resolves to a non-public IP" {
		t.Fatalf("status=%v err=%v", status, err)
	}
}

func TestSenderSignsHTTPSRequestAndDoesNotFollowRedirect(t *testing.T) {
	var received int
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received++
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if r.Header.Get("X-Webhook-Event-ID") != "e1" || r.Header.Get("X-Webhook-Delivery-ID") != "d1" {
			t.Error("missing stable identifiers")
		}
		if r.Header.Get("X-Webhook-Signature") != signature("secret", r.Header.Get("X-Webhook-Timestamp"), body) {
			t.Error("invalid request signature")
		}
		var event map[string]any
		if err := json.Unmarshal(body, &event); err != nil || event["id"] != "e1" {
			t.Errorf("body=%s err=%v", body, err)
		}
		w.Header().Set("Location", "https://127.0.0.1/private")
		w.WriteHeader(http.StatusFound)
	}))
	defer server.Close()
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	sender := Sender{
		Resolver: fixedResolver{ips: []net.IPAddr{{IP: net.ParseIP("1.1.1.1")}}},
		rootCAs:  pool,
		dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		},
	}
	job := Job{Delivery: Delivery{ID: "d1", EventID: "e1"}, EventType: "a", EventData: []byte(`{}`), URL: server.URL, Secret: "secret"}
	status, err := sender.Send(context.Background(), job)
	if err != nil || status == nil || *status != http.StatusFound || received != 1 {
		t.Fatalf("status=%v received=%d err=%v", status, received, err)
	}
}
