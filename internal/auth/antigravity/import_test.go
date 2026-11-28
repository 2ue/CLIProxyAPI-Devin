package antigravity

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type importTransport func(*http.Request) (*http.Response, error)

func (f importTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestImportedRefreshTokenValidation(t *testing.T) {
	for _, status := range []int{200, 400} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			token := "1//private-refresh-value"
			client := &http.Client{Transport: importTransport(func(r *http.Request) (*http.Response, error) {
				if errParse := r.ParseForm(); errParse != nil {
					t.Fatal(errParse)
				}
				if r.Form.Get("refresh_token") != token || r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("client_id") != ClientID {
					t.Fatal("incorrect token grant")
				}
				body := `{"access_token":"access","expires_in":3600}`
				if status != 200 {
					body = token
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
			})}
			service := NewAntigravityAuth(nil, client)
			bundle, errExchange := service.ExchangeRefreshToken(context.Background(), token)
			if status == 200 {
				if errExchange != nil || bundle.RefreshToken != token || bundle.AccessToken != "access" {
					t.Fatal("refresh grant failed")
				}
			} else if errExchange == nil || strings.Contains(errExchange.Error(), token) {
				t.Fatal("issuer response leaked or error missing")
			}
		})
	}
}
