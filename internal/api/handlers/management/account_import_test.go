package management

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/auth/antigravity"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func TestAccountImportFormats(t *testing.T) {
	token := "1//" + strings.Repeat("a", 30)
	for _, input := range []struct{ content, format string }{
		{token + "\r\n# comment\nrefresh_token=" + token, "text"},
		{`{"accounts":[{"token":{"refresh_token":"` + token + `"}},{"refreshToken":"` + token + `"}]}`, "json"},
	} {
		tokens, errParse := parseAccountImport(input.content, input.format)
		if errParse != nil || len(tokens) != 1 || tokens[0] != token {
			t.Fatalf("parse failed: %v, count=%d", errParse, len(tokens))
		}
	}
	for _, input := range []struct{ content, format string }{{"{}", "json"}, {"{broken", "json"}, {"ya29.access", "text"}, {token, "csv"}, {`{"refresh_token":123}`, "json"}} {
		if _, errParse := parseAccountImport(input.content, input.format); errParse == nil {
			t.Fatal("invalid format accepted")
		}
	}
}

type importedTestGoogleAuth struct{}

func (importedTestGoogleAuth) ExchangeRefreshToken(_ context.Context, token string) (*antigravity.TokenResponse, error) {
	if strings.HasSuffix(token, "b") {
		return nil, errors.New("issuer echoed sensitive credentials")
	}
	return &antigravity.TokenResponse{AccessToken: "private-access", RefreshToken: token, ExpiresIn: 3600}, nil
}
func (importedTestGoogleAuth) FetchUserInfo(context.Context, string) (string, error) {
	return "import@example.test", nil
}
func (importedTestGoogleAuth) FetchProjectID(context.Context, string) (string, error) {
	return "project-test", nil
}

func TestAccountImportValidationPersistenceAndDuplicates(t *testing.T) {
	previous := newImportedGoogleAuth
	newImportedGoogleAuth = func(*config.Config) importedGoogleAuth { return importedTestGoogleAuth{} }
	t.Cleanup(func() { newImportedGoogleAuth = previous })
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	h := NewHandlerWithoutConfigFilePath(&config.Config{AuthDir: dir}, coreauth.NewManager(nil, nil, nil))
	token := "1//" + strings.Repeat("a", 30)
	call := func(text string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Set(ConfigV8ContextKey, true)
		c.Request = httptest.NewRequest(http.MethodPost, "/v8/management/oauth/import?provider=antigravity", strings.NewReader(text))
		c.Request.Header.Set("Content-Type", "text/plain")
		h.ImportOAuthV8(c)
		return recorder
	}
	r := call(token + "\n1//" + strings.Repeat("b", 30))
	if r.Code != 200 {
		t.Fatalf("HTTP %d", r.Code)
	}
	if strings.Contains(r.Body.String(), token) || strings.Contains(r.Body.String(), "private-access") || strings.Contains(r.Body.String(), "sensitive") {
		t.Fatal("credentials leaked")
	}
	name := antigravity.CredentialFileName("import@example.test")
	data, errRead := os.ReadFile(filepath.Join(dir, name))
	if errRead != nil {
		t.Fatal(errRead)
	}
	var saved map[string]any
	if errDecode := json.Unmarshal(data, &saved); errDecode != nil {
		t.Fatal(errDecode)
	}
	if saved["refresh_token"] != token || saved["project_id"] != "project-test" {
		t.Fatal("account data not preserved")
	}
	r = call(token)
	if !strings.Contains(r.Body.String(), "already exists") {
		t.Fatal("duplicate was not detected")
	}
	after, _ := os.ReadFile(filepath.Join(dir, name))
	if string(after) != string(data) {
		t.Fatal("existing credential was overwritten")
	}
}
