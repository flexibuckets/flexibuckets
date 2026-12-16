package webhooks

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// ErrBlockedAddress: the webhook URL leads somewhere webhooks may not go.
var ErrBlockedAddress = errors.New("webhooks: address not allowed")

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// addrAllowed decides whether a webhook may connect to ip. Link-local
// (which includes cloud metadata at 169.254.169.254), multicast and
// unspecified addresses are never allowed; loopback and private ranges
// only when allowPrivate.
func addrAllowed(ip netip.Addr, allowPrivate bool) bool {
	ip = ip.Unmap()
	switch {
	case !ip.IsValid(), ip.IsUnspecified(), ip.IsMulticast(), ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast(),
		ip.IsInterfaceLocalMulticast():
		return false
	case ip.IsLoopback(), ip.IsPrivate(), cgnat.Contains(ip):
		return allowPrivate
	}
	return true
}

// guardedClient checks every address it connects to, after DNS, so a name
// that resolves (or re-resolves) to a blocked address is caught. It
// follows no redirects: a 3xx counts as a failed delivery.
func guardedClient(allowPrivate bool, timeout time.Duration) *http.Client {
	d := &net.Dialer{
		Timeout: 5 * time.Second,
		Control: func(network, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !addrAllowed(ap.Addr(), allowPrivate) {
				return fmt.Errorf("%w: %s", ErrBlockedAddress, address)
			}
			return nil
		},
	}
	tr := &http.Transport{
		Proxy:                 nil, // a proxy would hide the real destination from the check
		DialContext:           d.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          50,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: timeout,
	}
	return &http.Client{
		Transport:     tr,
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// checkURL validates a webhook URL when it is saved. Hosts that are IP
// literals are checked here for a clear error; names are checked when
// delivering.
func checkURL(raw string, allowPrivate bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", &ValidationError{Msg: "Give the webhook a URL."}
	}
	if len(raw) > 2048 {
		return "", &ValidationError{Msg: "Webhook URLs can be 2048 characters at most."}
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", &ValidationError{Msg: "The URL must start with http:// or https:// and name a host."}
	}
	if u.User != nil {
		return "", &ValidationError{Msg: "Put credentials in the receiver, not the URL; check requests with the signing secret."}
	}
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil && !addrAllowed(ip, allowPrivate) {
		return "", &ValidationError{Msg: blockedMsg(allowPrivate)}
	}
	if !allowPrivate && (strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost")) {
		return "", &ValidationError{Msg: blockedMsg(false)}
	}
	u.Fragment = ""
	return u.String(), nil
}

func blockedMsg(allowPrivate bool) string {
	if allowPrivate {
		return "Webhooks can't call link-local or metadata addresses."
	}
	return "Webhooks can't call this server's network or private addresses. An admin can allow them with WEBHOOK_ALLOW_PRIVATE=true."
}

// describe turns a delivery error into a short message for the log.
func describe(err error) string {
	switch {
	case errors.Is(err, ErrBlockedAddress):
		return "blocked: the URL resolves to a private or link-local address"
	case errors.Is(err, context.DeadlineExceeded):
		return "timed out"
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		if ue.Timeout() {
			return "timed out"
		}
		err = ue.Err
	}
	msg := err.Error()
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
}
