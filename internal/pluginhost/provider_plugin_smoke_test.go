package pluginhost

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/providercaps"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
)

// TestProviderPluginModuleEndToEnd loads the reference provider plugin as a real
// shared library and checks the capabilities it publishes. Build the artifact
// first; the test skips when it is absent:
//
//	cd examples/plugin/provider-profile/go
//	go build -buildmode=c-shared -o provider-profile.so .   # or .dll on Windows
func TestProviderPluginModuleEndToEnd(t *testing.T) {
	extension := ".so"
	if runtime.GOOS == "windows" {
		extension = ".dll"
	}
	source := filepath.Join("..", "..", "examples", "plugin", "provider-profile", "go", "provider-profile"+extension)
	raw, errRead := os.ReadFile(source)
	if errRead != nil {
		t.Skipf("built plugin module unavailable: %v", errRead)
	}
	dir := filepath.Join(os.TempDir(), "cliproxy-plugin-smoke")
	if errMkdir := os.MkdirAll(dir, 0o755); errMkdir != nil {
		t.Fatalf("mkdir: %v", errMkdir)
	}
	if errWrite := os.WriteFile(filepath.Join(dir, "provider-profile"+extension), raw, 0o755); errWrite != nil {
		t.Fatalf("write plugin: %v", errWrite)
	}
	enabled := true
	cfg := &config.Config{}
	cfg.Plugins.Enabled = true
	cfg.Plugins.Dir = dir
	cfg.Plugins.Configs = map[string]config.PluginInstanceConfig{
		"provider-profile": {Enabled: &enabled, Priority: 5},
	}

	host := New()
	t.Cleanup(func() { host.ShutdownAllContext(context.Background()) })
	providercaps.ClearPluginProfiles()
	helps.ClearPluginUsageParsers()
	t.Cleanup(func() {
		providercaps.ClearPluginProfiles()
		helps.ClearPluginUsageParsers()
	})
	host.ApplyConfig(context.Background(), cfg)

	profiles := providercaps.Snapshot()
	if len(profiles) != 1 || profiles[0].Provider != "acme-chat" {
		t.Fatalf("profiles = %+v, want the acme-chat profile", profiles)
	}
	if profiles[0].DisplayName != "Acme Chat" || profiles[0].WebSearch == nil || !*profiles[0].WebSearch {
		t.Fatalf("profile = %+v", profiles[0])
	}
	detail := helps.ParsePluginExecutorResponseUsage("acme-wire", []byte(`{"usage":{"prompt_tokens":5,"completion_tokens":6,"total_tokens":11}}`))
	if detail.InputTokens != 5 || detail.OutputTokens != 6 || detail.TotalTokens != 11 {
		t.Fatalf("detail = %+v, want usage parsed by the plugin module", detail)
	}
	var buffer helps.StreamUsageBuffer
	helps.ObservePluginExecutorStreamUsage("acme-wire", []byte("data: {\"delta\":\"hello\",\"acme_usage\":{\"input\":5,\"output\":1}}\n"), &buffer)
	streamDetail, ok := buffer.Detail()
	if !ok || streamDetail.InputTokens != 5 || streamDetail.OutputTokens != 1 {
		t.Fatalf("stream detail = %+v ok=%v", streamDetail, ok)
	}
}
