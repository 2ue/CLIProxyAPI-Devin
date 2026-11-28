package antigravity

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/MoeForge/moego/json"
)

// ExchangeRefreshToken validates imported credentials without exposing upstream bodies.
func (o *AntigravityAuth) ExchangeRefreshToken(ctx context.Context, refreshToken string) (*TokenResponse, error) {
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}, "client_id": {ClientID}, "client_secret": {ClientSecret}}
	req, errRequest := http.NewRequestWithContext(ctx, http.MethodPost, TokenEndpoint, strings.NewReader(form.Encode()))
	if errRequest != nil {
		return nil, fmt.Errorf("cannot create refresh request")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, errDo := o.httpClient.Do(req)
	if errDo != nil {
		return nil, fmt.Errorf("cannot reach credential issuer")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("refresh token rejected (HTTP %d)", response.StatusCode)
	}
	body, errRead := readBoundedResponseBody(response.Body, maxAntigravityAuthResponseBytes)
	if errRead != nil {
		return nil, fmt.Errorf("cannot read credential response")
	}
	var token TokenResponse
	if errDecode := json.Unmarshal(body, &token); errDecode != nil || strings.TrimSpace(token.AccessToken) == "" {
		return nil, fmt.Errorf("credential issuer returned no access token")
	}
	if token.RefreshToken == "" {
		token.RefreshToken = refreshToken
	}
	return &token, nil
}
