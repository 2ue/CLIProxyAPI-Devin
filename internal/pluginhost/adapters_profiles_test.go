package pluginhost

import (
	"context"
	"errors"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/providercaps"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	coreusage "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type fakeUsageParser struct {
	formats     []string
	formatsErr  panicOnFormats
	detail      pluginapi.UsageDetail
	handled     bool
	firstToken  bool
	parseErr    error
	parseCalls  []pluginapi.UsageParseRequest
	formatsHits int
}

type panicOnFormats bool

func (p *fakeUsageParser) Formats() []string {
	if bool(p.formatsErr) {
		panic("formats exploded")
	}
	p.formatsHits++
	return append([]string(nil), p.formats...)
}

func (p *fakeUsageParser) ParseUsage(_ context.Context, req pluginapi.UsageParseRequest) (pluginapi.UsageParseResponse, error) {
	p.parseCalls = append(p.parseCalls, req)
	if p.parseErr != nil {
		return pluginapi.UsageParseResponse{}, p.parseErr
	}
	return pluginapi.UsageParseResponse{
		Handled:    p.handled,
		Detail:     p.detail,
		FirstToken: p.firstToken,
	}, nil
}

func resetProviderCapabilities(t *testing.T) {
	t.Helper()
	providercaps.Clear()
	helps.ClearPluginUsageParsers()
	t.Cleanup(func() {
		providercaps.Clear()
		helps.ClearPluginUsageParsers()
	})
}

func TestRefreshCapabilityRegistriesRegistersProviderProfiles(t *testing.T) {
	resetProviderCapabilities(t)
	record := normalizeTestCapabilityRecord(capabilityRecord{
		id:       "profile-plugin",
		priority: 4,
		plugin: pluginapi.Plugin{
			Capabilities: pluginapi.Capabilities{
				ProviderProfiles: []pluginapi.ProviderProfile{
					{Provider: " Acme-Search ", DisplayName: "Acme", WebSearch: capabilityBool(true)},
				},
			},
		},
	})
	host := newHostWithRecords(record)
	host.refreshCapabilityRegistries([]capabilityRecord{record})

	profile, ok := providercaps.Lookup("acme-search")
	if !ok {
		t.Fatal("provider profile was not registered")
	}
	if profile.Owner != record.id || profile.DisplayName != "Acme" {
		t.Fatalf("profile = %+v, want owner %q display Acme", profile, record.id)
	}
	if profile.WebSearch == nil || !*profile.WebSearch {
		t.Fatalf("web search = %v, want true", profile.WebSearch)
	}
	if support := providercaps.WebSearchSupport("acme-search"); support == nil || !*support {
		t.Fatalf("WebSearchSupport = %v, want true", support)
	}
}

func TestRefreshCapabilityRegistriesDropsProfilesForInactivePlugins(t *testing.T) {
	resetProviderCapabilities(t)
	record := normalizeTestCapabilityRecord(capabilityRecord{
		id: "profile-plugin",
		plugin: pluginapi.Plugin{
			Capabilities: pluginapi.Capabilities{
				ProviderProfiles: []pluginapi.ProviderProfile{{Provider: "acme"}},
			},
		},
	})
	host := newHostWithRecords(record)
	host.refreshCapabilityRegistries([]capabilityRecord{record})
	if _, ok := providercaps.Lookup("acme"); !ok {
		t.Fatal("provider profile was not registered")
	}

	host.refreshCapabilityRegistries(nil)
	if _, ok := providercaps.Lookup("acme"); ok {
		t.Fatal("provider profile outlived its plugin")
	}
}

func TestRefreshCapabilityRegistriesSkipsFusedPluginProfiles(t *testing.T) {
	resetProviderCapabilities(t)
	record := normalizeTestCapabilityRecord(capabilityRecord{
		id: "profile-plugin",
		plugin: pluginapi.Plugin{
			Capabilities: pluginapi.Capabilities{
				ProviderProfiles: []pluginapi.ProviderProfile{{Provider: "acme"}},
			},
		},
	})
	host := newHostWithRecords(record)
	host.fusePlugin(record.id, "ProviderProfiles", "boom")
	host.refreshCapabilityRegistries([]capabilityRecord{record})
	if _, ok := providercaps.Lookup("acme"); ok {
		t.Fatal("a fused plugin still published a provider profile")
	}
}

func TestRefreshUsageParsersRoutesByFormat(t *testing.T) {
	resetProviderCapabilities(t)
	parser := &fakeUsageParser{
		formats: []string{"custom-wire", " CUSTOM-WIRE "},
		handled: true,
		detail:  pluginapi.UsageDetail{InputTokens: 21, OutputTokens: 4, TotalTokens: 25},
	}
	record := normalizeTestCapabilityRecord(capabilityRecord{
		id:       "usage-plugin",
		priority: 3,
		plugin: pluginapi.Plugin{
			Capabilities: pluginapi.Capabilities{UsageParser: parser},
		},
	})
	host := newHostWithRecords(record)
	host.refreshCapabilityRegistries([]capabilityRecord{record})

	detail := helps.ParsePluginExecutorResponseUsage("CUSTOM-WIRE", []byte(`{"tokens":21}`))
	if detail.InputTokens != 21 || detail.OutputTokens != 4 || detail.TotalTokens != 25 {
		t.Fatalf("detail = %+v, want plugin counters", detail)
	}
	if len(parser.parseCalls) != 1 {
		t.Fatalf("parse calls = %d, want 1", len(parser.parseCalls))
	}
	if parser.parseCalls[0].Phase != pluginapi.UsagePhaseResponse || parser.parseCalls[0].Format != "CUSTOM-WIRE" {
		t.Fatalf("parse request = %+v", parser.parseCalls[0])
	}
	if parser.formatsHits != 1 {
		t.Fatalf("formats calls = %d, want one resolution per refresh", parser.formatsHits)
	}
}

func TestRefreshUsageParsersKeepsBuiltinFormatsWhenParserDeclines(t *testing.T) {
	resetProviderCapabilities(t)
	payload := []byte(`{"usage":{"prompt_tokens":8,"completion_tokens":2,"total_tokens":10}}`)
	want := helps.ParsePluginExecutorResponseUsage("chat-completions", payload)

	parser := &fakeUsageParser{formats: []string{"chat-completions"}, handled: false}
	record := normalizeTestCapabilityRecord(capabilityRecord{
		id: "usage-plugin",
		plugin: pluginapi.Plugin{
			Capabilities: pluginapi.Capabilities{UsageParser: parser},
		},
	})
	host := newHostWithRecords(record)
	host.refreshCapabilityRegistries([]capabilityRecord{record})

	got := helps.ParsePluginExecutorResponseUsage("chat-completions", payload)
	if got != want {
		t.Fatalf("declining plugin parser changed built-in accounting: got %+v, want %+v", got, want)
	}
}

func TestRefreshUsageParsersRemovesParsersOnFuseAndRefresh(t *testing.T) {
	resetProviderCapabilities(t)
	parser := &fakeUsageParser{formats: []string{"custom-wire"}, handled: true, detail: pluginapi.UsageDetail{InputTokens: 3}}
	record := normalizeTestCapabilityRecord(capabilityRecord{
		id: "usage-plugin",
		plugin: pluginapi.Plugin{
			Capabilities: pluginapi.Capabilities{UsageParser: parser},
		},
	})
	host := newHostWithRecords(record)
	host.refreshCapabilityRegistries([]capabilityRecord{record})
	if got := helps.ParsePluginExecutorResponseUsage("custom-wire", []byte(`{}`)); got.InputTokens != 3 {
		t.Fatalf("detail = %+v, want plugin counters", got)
	}

	host.fusePlugin(record.id, "UsageParser.ParseUsage", "boom")
	if got := helps.ParsePluginExecutorResponseUsage("custom-wire", []byte(`{}`)); got.InputTokens != 0 {
		t.Fatalf("fused plugin still answered: %+v", got)
	}

	host.refreshCapabilityRegistries(nil)
	if helps.PluginUsageParsersConfigured() {
		t.Fatal("usage parsers survived an empty refresh")
	}
}

func TestUsageParserAdapterSkipsStaleIdentity(t *testing.T) {
	resetProviderCapabilities(t)
	parser := &fakeUsageParser{formats: []string{"custom-wire"}, handled: true, detail: pluginapi.UsageDetail{InputTokens: 6}}
	record := normalizeTestCapabilityRecord(capabilityRecord{
		id:      "usage-plugin",
		version: "v1",
		plugin: pluginapi.Plugin{
			Capabilities: pluginapi.Capabilities{UsageParser: parser},
		},
	})
	host := newHostWithRecords(record)
	host.refreshCapabilityRegistries([]capabilityRecord{record})

	staleRecord := record
	staleRecord.version = "v2"
	setHostSnapshotForTest(host, true, staleRecord)
	if got := helps.ParsePluginExecutorResponseUsage("custom-wire", []byte(`{}`)); got.InputTokens != 0 {
		t.Fatalf("stale plugin identity answered: %+v", got)
	}
}

func TestRefreshUsageParsersSkipsPanickingFormats(t *testing.T) {
	resetProviderCapabilities(t)
	parser := &fakeUsageParser{formats: []string{"custom-wire"}, formatsErr: true, handled: true}
	record := normalizeTestCapabilityRecord(capabilityRecord{
		id: "usage-plugin",
		plugin: pluginapi.Plugin{
			Capabilities: pluginapi.Capabilities{UsageParser: parser},
		},
	})
	host := newHostWithRecords(record)
	host.refreshCapabilityRegistries([]capabilityRecord{record})

	if helps.PluginUsageParsersConfigured() {
		t.Fatal("a panicking Formats() registered a parser")
	}
	if !host.isPluginFused(record.id) {
		t.Fatal("a panicking Formats() did not fuse the plugin")
	}
}

func TestUsageParserAdapterStreamAndTTFT(t *testing.T) {
	resetProviderCapabilities(t)
	parser := &fakeUsageParser{
		formats:    []string{"custom-wire"},
		handled:    true,
		detail:     pluginapi.UsageDetail{InputTokens: 5, OutputTokens: 1, TotalTokens: 6},
		firstToken: true,
	}
	record := normalizeTestCapabilityRecord(capabilityRecord{
		id: "usage-plugin",
		plugin: pluginapi.Plugin{
			Capabilities: pluginapi.Capabilities{UsageParser: parser},
		},
	})
	host := newHostWithRecords(record)
	host.refreshCapabilityRegistries([]capabilityRecord{record})

	var buffer helps.StreamUsageBuffer
	helps.ObservePluginExecutorStreamUsage("custom-wire", []byte(`{"event":"tokens"}`), &buffer)
	detail, ok := buffer.Detail()
	if !ok || detail.InputTokens != 5 || detail.OutputTokens != 1 {
		t.Fatalf("stream detail = %+v ok=%v", detail, ok)
	}
	if len(parser.parseCalls) != 1 || parser.parseCalls[0].Phase != pluginapi.UsagePhaseStreamEvent {
		t.Fatalf("parse calls = %+v", parser.parseCalls)
	}

	reporter := helps.NewUsageReporter(context.Background(), "custom", "custom-model", nil)
	reporter.StartResponseTTFT()
	helps.ObservePluginExecutorStreamTTFT("custom-wire", reporter, []byte(`{"event":"delta"}`))
	if !reporter.IsTTFTSet() {
		t.Fatal("plugin first-token flag did not record time-to-first-token")
	}
	if len(parser.parseCalls) != 2 || parser.parseCalls[1].Phase != pluginapi.UsagePhaseStreamTTFT {
		t.Fatalf("parse calls = %+v", parser.parseCalls)
	}
}

func TestUsageParserAdapterErrorFallsThrough(t *testing.T) {
	resetProviderCapabilities(t)
	parser := &fakeUsageParser{
		formats:  []string{"custom-wire"},
		handled:  true,
		parseErr: errors.New("upstream accounting unavailable"),
	}
	record := normalizeTestCapabilityRecord(capabilityRecord{
		id: "usage-plugin",
		plugin: pluginapi.Plugin{
			Capabilities: pluginapi.Capabilities{UsageParser: parser},
		},
	})
	host := newHostWithRecords(record)
	host.refreshCapabilityRegistries([]capabilityRecord{record})

	detail := helps.ParsePluginExecutorResponseUsage("custom-wire", []byte(`{"usage":{"prompt_tokens":4}}`))
	if detail.InputTokens != 4 {
		t.Fatalf("detail = %+v, want the built-in fallback", detail)
	}
	if host.isPluginFused(record.id) {
		t.Fatal("a parser error fused the plugin")
	}
}

func capabilityBool(value bool) *bool { return &value }

var _ = coreusage.Detail{}

func TestRefreshCapabilityRegistriesReplacesProfilesOnReconfigure(t *testing.T) {
	resetProviderCapabilities(t)
	record := normalizeTestCapabilityRecord(capabilityRecord{
		id: "profile-plugin",
		plugin: pluginapi.Plugin{
			Capabilities: pluginapi.Capabilities{
				ProviderProfiles: []pluginapi.ProviderProfile{{Provider: "acme", DisplayName: "Acme"}},
			},
		},
	})
	host := newHostWithRecords(record)
	host.refreshCapabilityRegistries([]capabilityRecord{record})

	reconfigured := record
	reconfigured.plugin = pluginapi.Plugin{
		Capabilities: pluginapi.Capabilities{
			ProviderProfiles: []pluginapi.ProviderProfile{
				{Provider: "acme", DisplayName: "Acme Reconfigured"},
				{Provider: "acme-code", DisplayName: "Acme Code"},
			},
		},
	}
	setHostSnapshotForTest(host, true, reconfigured)
	host.refreshCapabilityRegistries([]capabilityRecord{reconfigured})

	profile, ok := providercaps.Lookup("acme")
	if !ok || profile.DisplayName != "Acme Reconfigured" {
		t.Fatalf("profile = %+v ok=%v, want the reconfigured label", profile, ok)
	}
	if _, ok := providercaps.Lookup("acme-code"); !ok {
		t.Fatal("newly declared provider was not published")
	}
	if len(providercaps.Snapshot()) != 2 {
		t.Fatalf("profiles = %+v, want two entries", providercaps.Snapshot())
	}
}
