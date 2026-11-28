package management

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/auth/antigravity"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

type importedGoogleAuth interface {
	ExchangeRefreshToken(context.Context, string) (*antigravity.TokenResponse, error)
	FetchUserInfo(context.Context, string) (string, error)
	FetchProjectID(context.Context, string) (string, error)
}

var newImportedGoogleAuth = func(cfg *config.Config) importedGoogleAuth {
	return antigravity.NewAntigravityAuth(cfg, nil)
}

func parseAccountImport(content, format string) ([]string, error) {
	if len(content) == 0 || len(content) > 2<<20 {
		return nil, errors.New("provide 1 byte to 2 MiB of account data")
	}
	var tokens []string
	if format == "json" {
		var value any
		if errDecode := json.Unmarshal([]byte(content), &value); errDecode != nil {
			return nil, errors.New("invalid account JSON")
		}
		var collect func(any, int) error
		collect = func(v any, depth int) error {
			if depth > 12 {
				return errors.New("account JSON is too deeply nested")
			}
			switch item := v.(type) {
			case map[string]any:
				for key, child := range item {
					if key == "refresh_token" || key == "refreshToken" {
						token, ok := child.(string)
						if !ok {
							return errors.New("refresh_token must be a string")
						}
						tokens = append(tokens, strings.TrimSpace(token))
					} else if errCollect := collect(child, depth+1); errCollect != nil {
						return errCollect
					}
				}
			case []any:
				for _, child := range item {
					if errCollect := collect(child, depth+1); errCollect != nil {
						return errCollect
					}
				}
			}
			return nil
		}
		if errCollect := collect(value, 0); errCollect != nil {
			return nil, errCollect
		}
	} else if format == "text" {
		for _, line := range strings.Split(content, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			line = strings.TrimSpace(strings.TrimPrefix(line, "refresh_token="))
			tokens = append(tokens, line)
		}
	} else {
		return nil, errors.New("format must be json or text")
	}
	seen, result := map[string]bool{}, []string{}
	for _, token := range tokens {
		if !strings.HasPrefix(token, "1//") || len(token) < 23 || len(token) > 512 || strings.ContainsAny(token, " \t\r\n\"'") {
			return nil, errors.New("invalid Google refresh token")
		}
		if !seen[token] {
			seen[token] = true
			result = append(result, token)
		}
	}
	if len(result) == 0 || len(result) > 100 {
		return nil, errors.New("import requires 1 to 100 distinct accounts")
	}
	return result, nil
}

// ImportGoogleAccounts accepts project onboarding formats and persists only validated credentials.
func (h *Handler) ImportGoogleAccounts(c *gin.Context) {
	if h.authManager == nil {
		c.JSON(503, gin.H{"error": "auth manager unavailable"})
		return
	}
	var input struct {
		Format   string `json:"format"`
		Content  string `json:"content"`
		ProxyURL string `json:"proxy_url"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 3<<20)
	if c.ContentType() == "text/plain" {
		raw, errRead := io.ReadAll(c.Request.Body)
		if errRead != nil {
			c.JSON(400, gin.H{"error": "cannot read import body"})
			return
		}
		input.Format, input.Content = "text", string(raw)
	} else if errBind := c.ShouldBindJSON(&input); errBind != nil {
		c.JSON(400, gin.H{"error": "invalid import body"})
		return
	}
	tokens, errParse := parseAccountImport(input.Content, input.Format)
	if errParse != nil {
		c.JSON(400, gin.H{"error": errParse.Error()})
		return
	}
	cfg := h.oauthConfigWithProxy(strings.TrimSpace(input.ProxyURL))
	service := newImportedGoogleAuth(cfg)
	results := make([]gin.H, 0, len(tokens))
	for index, token := range tokens {
		result := gin.H{"index": index + 1, "ok": false}
		func() {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
			defer cancel()
			bundle, errExchange := service.ExchangeRefreshToken(ctx, token)
			if errExchange != nil {
				result["error"] = "credential validation failed"
				return
			}
			email, errInfo := service.FetchUserInfo(ctx, bundle.AccessToken)
			if errInfo != nil || strings.TrimSpace(email) == "" {
				result["error"] = "cannot resolve account identity"
				return
			}
			name := antigravity.CredentialFileName(email)
			if _, errStat := os.Lstat(filepath.Join(h.currentHandlerAuthDir(), name)); errStat == nil || !os.IsNotExist(errStat) {
				result["error"] = "account already exists; use re-login to replace it"
				return
			}
			project, _ := service.FetchProjectID(ctx, bundle.AccessToken)
			now := time.Now()
			data := map[string]any{"type": "antigravity", "email": email, "access_token": bundle.AccessToken,
				"refresh_token": bundle.RefreshToken, "expires_in": bundle.ExpiresIn, "timestamp": now.UnixMilli(),
				"expired": now.Add(time.Duration(bundle.ExpiresIn) * time.Second).Format(time.RFC3339)}
			if project != "" {
				data["project_id"] = project
			}
			if input.ProxyURL != "" {
				data["proxy_url"] = strings.TrimSpace(input.ProxyURL)
			}
			raw, errMarshal := json.Marshal(data)
			if errMarshal != nil {
				result["error"] = "cannot encode account"
				return
			}
			if errWrite := h.writeAuthFile(withV8AuthFileMutation(c.Request.Context()), name, raw); errWrite != nil {
				result["error"] = "cannot persist account"
				return
			}
			result["ok"], result["name"], result["email"] = true, name, email
		}()
		results = append(results, result)
	}
	c.JSON(200, gin.H{"results": results})
}
