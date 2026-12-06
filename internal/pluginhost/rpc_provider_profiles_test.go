package pluginhost

import (
	"context"
	"testing"

	"github.com/MoeForge/moego/json"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/providercaps"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func providerProfileTestPlugin(parser pluginapi.UsageParser) pluginapi.Plugin {
	plugin := validTestPlugin("provider-profile-test")
	plugin.Capabilities.ProviderProfiles = []pluginapi.ProviderProfile{
		{Provider: "Acme-Chat", DisplayName: "Acme Chat", WebSearch: capabilityBool(true)},
		{Provider: "acme-code", DisplayName: "Acme Code", WebSearch: capabilityBool(false)},
		{Provider: ""},
	}
	plugin.Capabilities.UsageParser = parser
	return plugin
}

func registerProviderProfileTestPlugin(t *testing.T, host *Host, plugin pluginapi.Plugin, schemaVersion uint32) (capabilityRecord, pluginapi.Plugin) {
	t.Helper()
	lookup := newTestSymbolLookup(&testPlugin{registerResult: plugin})
	lookup.schemaVersion = schemaVersion
	registered, errRegister := registerRPCPlugin(context.Background(), host, "rpc-provider-profile", lookup, pluginabi.MethodPluginRegister, nil)
	if errRegister != nil {
		t.Fatalf("registerRPCPlugin() error = %v", errRegister)
	}
	record := normalizeTestCapabilityRecord(capabilityRecord{
		id:      "rpc-provider-profile",
		version: registered.Metadata.Version,
		meta:    registered.Metadata,
		plugin:  registered,
	})
	return record, registered
}

func TestRPCRegistrationCarriesProviderProfilesAndUsageParser(t *testing.T) {
	resetProviderCapabilities(t)
	parser := &fakeUsageParser{
		formats: []string{"acme-wire"},
		handled: true,
		detail:  pluginapi.UsageDetail{InputTokens: 12, OutputTokens: 3, TotalTokens: 15},
	}
	host := New()
	record, registered := registerProviderProfileTestPlugin(t, host, providerProfileTestPlugin(parser), pluginabi.SchemaVersionProviderProfiles)

	if len(registered.Capabilities.ProviderProfiles) != 2 {
		t.Fatalf("provider profiles = %+v, want two normalized entries", registered.Capabilities.ProviderProfiles)
	}
	if registered.Capabilities.ProviderProfiles[0].Provider != "acme-chat" {
		t.Fatalf("provider key = %q, want normalized acme-chat", registered.Capabilities.ProviderProfiles[0].Provider)
	}
	if registered.Capabilities.UsageParser == nil {
		t.Fatal("usage parser was not wired through the RPC layer")
	}

	setHostSnapshotForTest(host, true, record)
	host.refreshCapabilityRegistries([]capabilityRecord{record})

	profile, ok := providercaps.Lookup("acme-chat")
	if !ok || profile.DisplayName != "Acme Chat" || profile.WebSearch == nil || !*profile.WebSearch {
		t.Fatalf("profile = %+v ok=%v", profile, ok)
	}
	if support := providercaps.WebSearchSupport("acme-code"); support == nil || *support {
		t.Fatalf("acme-code web search = %v, want false", support)
	}

	detail := helps.ParsePluginExecutorResponseUsage("acme-wire", []byte(`{"tokens":12}`))
	if detail.InputTokens != 12 || detail.OutputTokens != 3 || detail.TotalTokens != 15 {
		t.Fatalf("detail = %+v, want counters from the plugin over the ABI", detail)
	}
	if len(parser.parseCalls) != 1 || parser.parseCalls[0].Format != "acme-wire" {
		t.Fatalf("parse calls = %+v", parser.parseCalls)
	}
}

func TestRPCRegistrationIgnoresProviderProfilesBeforeSchema11(t *testing.T) {
	resetProviderCapabilities(t)
	host := New()
	record, registered := registerProviderProfileTestPlugin(t, host, providerProfileTestPlugin(&fakeUsageParser{formats: []string{"acme-wire"}}), pluginabi.SchemaVersionMultiAuthProviders)

	if len(registered.Capabilities.ProviderProfiles) != 0 {
		t.Fatalf("provider profiles = %+v, want none on schema 10", registered.Capabilities.ProviderProfiles)
	}
	if registered.Capabilities.UsageParser != nil {
		t.Fatal("usage parser was accepted on schema 10")
	}

	setHostSnapshotForTest(host, true, record)
	host.refreshCapabilityRegistries([]capabilityRecord{record})
	if _, ok := providercaps.Lookup("acme-chat"); ok {
		t.Fatal("a schema 10 plugin published a provider profile")
	}
	if helps.PluginUsageParsersConfigured() {
		t.Fatal("a schema 10 plugin registered a usage parser")
	}
}

func TestRPCCapabilitiesAdvertiseProviderProfiles(t *testing.T) {
	plugin := providerProfileTestPlugin(&fakeUsageParser{})
	caps := rpcCapabilitiesFromPlugin(plugin)
	if !caps.UsageParser {
		t.Fatal("usage_parser capability = false, want true")
	}
	if len(caps.ProviderProfiles) != 2 {
		t.Fatalf("provider_profiles = %+v, want two entries", caps.ProviderProfiles)
	}
	raw, errMarshal := json.Marshal(caps)
	if errMarshal != nil {
		t.Fatalf("Marshal() error = %v", errMarshal)
	}
	var decoded map[string]any
	if errUnmarshal := json.Unmarshal(raw, &decoded); errUnmarshal != nil {
		t.Fatalf("Unmarshal() error = %v", errUnmarshal)
	}
	profiles, ok := decoded["provider_profiles"].([]any)
	if !ok || len(profiles) != 2 {
		t.Fatalf("provider_profiles JSON = %#v", decoded["provider_profiles"])
	}
	first, _ := profiles[0].(map[string]any)
	if first["provider"] != "acme-chat" || first["display_name"] != "Acme Chat" || first["web_search"] != true {
		t.Fatalf("first profile JSON = %#v", first)
	}
	if decoded["usage_parser"] != true {
		t.Fatalf("usage_parser JSON = %#v, want true", decoded["usage_parser"])
	}
}
