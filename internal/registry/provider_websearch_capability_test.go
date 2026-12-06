package registry

import (
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/providercaps"
)

func capabilityBoolPointer(value bool) *bool { return &value }

func TestResponsesWebSearchProviderPathSupportKeepsBuiltinAnswers(t *testing.T) {
	providercaps.Clear()
	t.Cleanup(providercaps.Clear)

	cases := []struct {
		provider string
		want     *bool
	}{
		{provider: "codex", want: capabilityBoolPointer(true)},
		{provider: "claude", want: capabilityBoolPointer(true)},
		{provider: "antigravity", want: capabilityBoolPointer(true)},
		{provider: "xai", want: capabilityBoolPointer(true)},
		{provider: "gemini", want: capabilityBoolPointer(false)},
		{provider: "openai-compatibility", want: capabilityBoolPointer(false)},
		{provider: "openai-compatible-acme", want: capabilityBoolPointer(false)},
		{provider: "unknown-provider", want: nil},
	}
	for _, tc := range cases {
		got := responsesWebSearchProviderPathSupport(tc.provider)
		if tc.want == nil {
			if got != nil {
				t.Fatalf("%s: got %v, want nil", tc.provider, *got)
			}
			continue
		}
		if got == nil || *got != *tc.want {
			t.Fatalf("%s: got %v, want %v", tc.provider, got, *tc.want)
		}
	}
}

func TestResponsesWebSearchProviderPathSupportUsesProviderProfile(t *testing.T) {
	providercaps.Clear()
	t.Cleanup(providercaps.Clear)

	providercaps.RegisterProfiles("plugin-a", 5, []providercaps.Profile{
		{Provider: "plugin-search", WebSearch: capabilityBoolPointer(true)},
		{Provider: "plugin-no-search", WebSearch: capabilityBoolPointer(false)},
		{Provider: "plugin-undeclared"},
	})
	if got := responsesWebSearchProviderPathSupport("Plugin-Search"); got == nil || !*got {
		t.Fatalf("declared provider: got %v, want true", got)
	}
	if got := responsesWebSearchProviderPathSupport("plugin-no-search"); got == nil || *got {
		t.Fatalf("declared provider: got %v, want false", got)
	}
	if got := responsesWebSearchProviderPathSupport("plugin-undeclared"); got != nil {
		t.Fatalf("undeclared capability: got %v, want nil", *got)
	}

	providercaps.UnregisterOwner("plugin-a")
	if got := responsesWebSearchProviderPathSupport("plugin-search"); got != nil {
		t.Fatalf("after unregister: got %v, want nil", *got)
	}
}

func TestResponsesWebSearchProviderPathSupportKeepsBuiltinPrecedence(t *testing.T) {
	providercaps.Clear()
	t.Cleanup(providercaps.Clear)
	providercaps.RegisterProfiles("plugin-a", 5, []providercaps.Profile{
		{Provider: "codex", WebSearch: capabilityBoolPointer(false)},
		{Provider: "openai-compatible-acme", WebSearch: capabilityBoolPointer(true)},
	})
	if got := responsesWebSearchProviderPathSupport("codex"); got == nil || !*got {
		t.Fatalf("codex: got %v, want the built-in answer true", got)
	}
	if got := responsesWebSearchProviderPathSupport("openai-compatible-acme"); got == nil || *got {
		t.Fatalf("openai-compatible-acme: got %v, want the built-in answer false", got)
	}
}
