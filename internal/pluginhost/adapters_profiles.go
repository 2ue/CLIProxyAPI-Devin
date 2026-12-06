package pluginhost

import (
	"context"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/providercaps"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	coreusage "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	log "github.com/sirupsen/logrus"
)

// refreshProviderProfiles republishes every plugin-declared provider profile in
// the host capability registry. It runs on registration, reconfigure, unload,
// and shutdown, so a removed or fused plugin never leaves a stale profile.
func (h *Host) refreshProviderProfiles(records []capabilityRecord) {
	providercaps.ClearPluginProfiles()
	if h == nil {
		return
	}
	for _, record := range records {
		profiles := record.plugin.Capabilities.ProviderProfiles
		if len(profiles) == 0 || h.isPluginFused(record.id) {
			continue
		}
		converted := make([]providercaps.Profile, 0, len(profiles))
		for _, profile := range profiles {
			converted = append(converted, providercaps.Profile{
				Provider:    profile.Provider,
				DisplayName: profile.DisplayName,
				WebSearch:   profile.WebSearch,
			})
		}
		if applied := providercaps.RegisterProfiles(record.id, record.priority, converted); applied > 0 {
			log.WithField("plugin_id", record.id).WithField("profiles", applied).Debug("pluginhost: provider profiles registered")
		}
	}
}

// refreshUsageParsers rebinds plugin usage parsers for the executor output
// formats they own. Formats are resolved once per refresh, so the request path
// only performs a map lookup.
func (h *Host) refreshUsageParsers(records []capabilityRecord) {
	helps.ClearPluginUsageParsers()
	if h == nil {
		return
	}
	for _, record := range records {
		parser := record.plugin.Capabilities.UsageParser
		if parser == nil || h.isPluginFused(record.id) {
			continue
		}
		formats := h.callUsageParserFormats(record, parser)
		if len(formats) == 0 {
			continue
		}
		adapter := &pluginUsageParserAdapter{
			host:     h,
			pluginID: record.id,
			path:     record.path,
			version:  record.version,
			parser:   parser,
		}
		for _, format := range formats {
			helps.RegisterPluginUsageParser(record.id, format, record.priority, adapter)
		}
	}
	if helps.PluginUsageParsersConfigured() {
		log.Debug("pluginhost: usage parsers registered")
	}
}

// refreshCapabilityRegistries re-registers every plugin-owned runtime registry
// entry: thinking appliers, provider profiles, and usage parsers.
func (h *Host) refreshCapabilityRegistries(records []capabilityRecord) {
	h.refreshThinkingProviders(records)
	h.refreshProviderProfiles(records)
	h.refreshUsageParsers(records)
}

func (h *Host) callUsageParserFormats(record capabilityRecord, parser pluginapi.UsageParser) (formats []string) {
	if h == nil || parser == nil || h.isPluginFused(record.id) || !h.recordCurrent(record) {
		return nil
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			h.fusePlugin(record.id, "UsageParser.Formats", recovered)
			formats = nil
		}
	}()
	seen := make(map[string]struct{})
	for _, format := range parser.Formats() {
		normalized := helps.NormalizePluginUsageProtocol(format)
		if normalized == "" {
			continue
		}
		if _, exists := seen[normalized]; exists {
			continue
		}
		seen[normalized] = struct{}{}
		formats = append(formats, normalized)
	}
	return formats
}

// pluginUsageParserAdapter bridges a plugin usage parser into the host usage
// helpers. Every call re-checks plugin identity so a reloaded plugin can never
// answer for its previous incarnation, and a panic fuses the plugin instead of
// breaking the request path.
type pluginUsageParserAdapter struct {
	host     *Host
	pluginID string
	path     string
	version  string
	parser   pluginapi.UsageParser
}

func (a *pluginUsageParserAdapter) available() bool {
	if a == nil || a.host == nil || a.parser == nil {
		return false
	}
	return !a.host.isPluginFused(a.pluginID) && a.host.pluginIdentityCurrent(a.pluginID, a.path, a.version)
}

func (a *pluginUsageParserAdapter) parse(protocol string, phase pluginapi.UsagePhase, payload []byte) (pluginapi.UsageParseResponse, bool) {
	if !a.available() {
		return pluginapi.UsageParseResponse{}, false
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			a.host.fusePlugin(a.pluginID, "UsageParser.ParseUsage", recovered)
		}
	}()
	resp, errParse := a.parser.ParseUsage(context.Background(), pluginapi.UsageParseRequest{
		Format:  protocol,
		Phase:   phase,
		Payload: payload,
	})
	if errParse != nil {
		log.WithField("plugin_id", a.pluginID).
			WithField("format", protocol).
			WithField("phase", string(phase)).
			Warnf("pluginhost: usage parser failed: %v", errParse)
		return pluginapi.UsageParseResponse{}, false
	}
	return resp, resp.Handled
}

func (a *pluginUsageParserAdapter) ParseResponseUsage(protocol string, payload []byte) (coreusage.Detail, bool) {
	resp, ok := a.parse(protocol, pluginapi.UsagePhaseResponse, payload)
	if !ok {
		return coreusage.Detail{}, false
	}
	return coreUsageDetailFromPlugin(resp.Detail), true
}

func (a *pluginUsageParserAdapter) ObserveStreamUsage(protocol string, payload []byte, buffer *helps.StreamUsageBuffer) bool {
	if buffer == nil {
		return false
	}
	resp, ok := a.parse(protocol, pluginapi.UsagePhaseStreamEvent, payload)
	if !ok {
		return false
	}
	detail := coreUsageDetailFromPlugin(resp.Detail)
	if helps.PluginUsageDetailPresent(detail) {
		helps.ObserveMergedStreamUsage(buffer, detail)
	}
	return true
}

func (a *pluginUsageParserAdapter) ObserveStreamTTFT(protocol string, payload []byte, reporter *helps.UsageReporter) bool {
	resp, ok := a.parse(protocol, pluginapi.UsagePhaseStreamTTFT, payload)
	if !ok {
		return false
	}
	if resp.FirstToken && reporter != nil {
		reporter.ObserveTokenEvent(true)
	}
	return true
}
