package autologincode

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"
	"time"
)

func TestPublicProviderURLSupportsBothProtocolsWithoutLocalAccess(t *testing.T) {
	t.Setenv("ICLOUD_API_AUTOLOGIN_ALLOW_INSECURE_HTTP", "true")
	for _, scheme := range []string{"http", "https"} {
		if err := ValidatePublicURL(scheme + "://codes.example.com:56133/get?id=1"); err != nil {
			t.Fatalf("%s rejected: %v", scheme, err)
		}
		for _, host := range []string{"127.0.0.1", "[::1]", "localhost", "codes.localhost", "codes.local", "codes.internal", "intranet", "10.0.0.1", "169.254.169.254"} {
			if err := ValidatePublicURL(scheme + "://" + host + "/get"); !errors.Is(err, ErrInvalidURL) {
				t.Fatalf("%s accepted local host %s", scheme, host)
			}
		}
	}
	for _, raw := range []string{"ftp://codes.example.com/get", "http://user:pass@codes.example.com/get", "http://codes.example.com/get#code", " http://codes.example.com/get"} {
		if !errors.Is(ValidatePublicURL(raw), ErrInvalidURL) {
			t.Fatal("unsafe provider URL accepted")
		}
	}
}

func TestPublicProviderFetchHTTPAndHTTPS(t *testing.T) {
	t.Setenv("ICLOUD_API_AUTOLOGIN_ALLOW_INSECURE_HTTP", "")
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Host != "codes.example.com" || r.URL.Path != "/poll" {
					t.Error("provider request changed")
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":{"otp":"654987"}}`))
			})
			var srv *httptest.Server
			if scheme == "https" {
				srv = httptest.NewTLSServer(handler)
			} else {
				srv = httptest.NewServer(handler)
			}
			defer srv.Close()
			// Route a public provider name to a local fixture only in this test.
			transport := srv.Client().Transport.(*http.Transport).Clone()
			transport.Proxy = nil
			if transport.TLSClientConfig != nil {
				u, _ := url.Parse(srv.URL)
				transport.TLSClientConfig.ServerName = u.Hostname()
			}
			transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
				if allowInsecureHTTP(ctx) {
					t.Error("public fetch enabled local development access")
				}
				return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
			}
			defer transport.CloseIdleConnections()
			client := &Client{httpClient: &http.Client{Transport: transport, Timeout: 5 * time.Second}}
			result, err := client.FetchPublic(context.Background(), scheme+"://codes.example.com/poll")
			if err != nil || result.Code != "654987" || result.Fingerprint == "" {
				t.Fatalf("provider fetch failed: %v", err)
			}
		})
	}
}

func TestPublicProviderDNSStillRejectsLoopbackWhenHTTPOptedIn(t *testing.T) {
	t.Setenv("ICLOUD_API_AUTOLOGIN_ALLOW_INSECURE_HTTP", "true")
	ctx := context.WithValue(context.Background(), publicOnlyContextKey{}, true)
	lookup := func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	dial := func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("private DNS target reached dial")
		return nil, nil
	}
	if _, err := dialPublic(ctx, "tcp", "codes.example.com:80", lookup, dial); !errors.Is(err, ErrInvalidURL) {
		t.Fatalf("loopback DNS accepted: %v", err)
	}
}
