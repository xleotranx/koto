package agent

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"
)

var reURL = regexp.MustCompile("(?i)https?://[^\\s<>\"`{}|\\\\^\\[\\]]+")

// ExtractURLs returns the http(s) URLs written in text, without the
// punctuation around them.
func ExtractURLs(text string) []string {
	var out []string
	for _, u := range reURL.FindAllString(text, -1) {
		for {
			trimmed := strings.TrimRight(u, ".,;:!?'*_")
			if strings.HasSuffix(trimmed, ")") && strings.Count(trimmed, ")") > strings.Count(trimmed, "(") {
				trimmed = trimmed[:len(trimmed)-1]
			}
			if trimmed == u {
				break
			}
			u = trimmed
		}
		if _, ok := urlKey(u); ok {
			out = append(out, u)
		}
	}
	return out
}

// urlKey returns the form of raw that equal URLs share.
func urlKey(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", false
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", false
	}
	u.Host = strings.ToLower(u.Host)
	u.Fragment, u.RawFragment = "", ""
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), true
}

var errNotPublic = errors.New("only public internet addresses can be fetched")

var sharedAddresses = netip.MustParsePrefix("100.64.0.0/10")

func isPublicAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !sharedAddresses.Contains(ip)
}

// newPublicHTTPClient returns a client that connects to public addresses
// only. It checks the address of each connection, so neither a redirect nor
// a hostname that resolves to a local address gets around it. It uses no
// proxy, which would hide that address.
func newPublicHTTPClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{
		Timeout: timeout,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !isPublicAddr(ap.Addr()) {
				return errNotPublic
			}
			return nil
		},
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext:         dialer.DialContext,
			ForceAttemptHTTP2:   true,
			TLSHandshakeTimeout: timeout,
			IdleConnTimeout:     30 * time.Second,
		},
	}
}
