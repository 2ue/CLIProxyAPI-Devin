package helps

import (
	"runtime/debug"
	"strings"
	"sync"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
	log "github.com/sirupsen/logrus"
)

// PluginUsageParser parses token usage for one or more executor output formats
// owned by a plugin. The host calls it before its built-in protocol parsing, so
// a plugin provider using a custom wire format still records usage.
//
// Implementations must be safe for concurrent use and must not retain payload
// slices after returning.
type PluginUsageParser interface {
	// ParseResponseUsage extracts usage from one complete non-streaming response.
	ParseResponseUsage(protocol string, payload []byte) (usage.Detail, bool)
	// ObserveStreamUsage extracts usage from one streaming event or line and
	// merges it into buffer. It reports whether the event was handled.
	ObserveStreamUsage(protocol string, payload []byte, buffer *StreamUsageBuffer) bool
	// ObserveStreamTTFT records the first token event on reporter. It reports
	// whether the event was handled.
	ObserveStreamTTFT(protocol string, payload []byte, reporter *UsageReporter) bool
}

type pluginUsageParserRecord struct {
	owner    string
	priority int
	sequence uint64
	parser   PluginUsageParser
}

var pluginUsageParsers = struct {
	mu      sync.RWMutex
	byOwner map[string]map[string]pluginUsageParserRecord
	nextSeq uint64
}{byOwner: make(map[string]map[string]pluginUsageParserRecord)}

// NormalizePluginUsageProtocol canonicalizes an executor output format for
// usage parser lookups.
func NormalizePluginUsageProtocol(protocol string) string {
	return strings.ToLower(strings.TrimSpace(protocol))
}

// RegisterPluginUsageParser binds parser to protocol for owner. Several owners
// may claim one protocol; the highest priority answers, and a later
// registration breaks a tie. It reports whether the binding was stored.
func RegisterPluginUsageParser(owner, protocol string, priority int, parser PluginUsageParser) bool {
	protocol = NormalizePluginUsageProtocol(protocol)
	owner = strings.TrimSpace(owner)
	if protocol == "" || owner == "" || parser == nil {
		return false
	}
	pluginUsageParsers.mu.Lock()
	defer pluginUsageParsers.mu.Unlock()
	pluginUsageParsers.nextSeq++
	byProtocol, ok := pluginUsageParsers.byOwner[owner]
	if !ok {
		byProtocol = make(map[string]pluginUsageParserRecord)
		pluginUsageParsers.byOwner[owner] = byProtocol
	}
	byProtocol[protocol] = pluginUsageParserRecord{
		owner:    owner,
		priority: priority,
		sequence: pluginUsageParsers.nextSeq,
		parser:   parser,
	}
	return true
}

// UnregisterPluginUsageParsers removes every parser owned by owner. A lower
// priority parser from another owner answers again after its removal.
func UnregisterPluginUsageParsers(owner string) {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return
	}
	pluginUsageParsers.mu.Lock()
	defer pluginUsageParsers.mu.Unlock()
	delete(pluginUsageParsers.byOwner, owner)
}

// ClearPluginUsageParsers removes every plugin-registered parser. Capability
// refreshes call it before re-registering active plugins.
func ClearPluginUsageParsers() {
	pluginUsageParsers.mu.Lock()
	defer pluginUsageParsers.mu.Unlock()
	pluginUsageParsers.byOwner = make(map[string]map[string]pluginUsageParserRecord)
}

// PluginUsageParsersConfigured reports whether any plugin parser is registered.
func PluginUsageParsersConfigured() bool {
	pluginUsageParsers.mu.RLock()
	defer pluginUsageParsers.mu.RUnlock()
	return len(pluginUsageParsers.byOwner) > 0
}

func pluginUsageParserFor(protocol string) PluginUsageParser {
	protocol = NormalizePluginUsageProtocol(protocol)
	if protocol == "" {
		return nil
	}
	pluginUsageParsers.mu.RLock()
	defer pluginUsageParsers.mu.RUnlock()
	var winner pluginUsageParserRecord
	found := false
	for _, byProtocol := range pluginUsageParsers.byOwner {
		record, ok := byProtocol[protocol]
		if !ok {
			continue
		}
		if !found || record.priority > winner.priority || (record.priority == winner.priority && record.sequence > winner.sequence) {
			winner = record
			found = true
		}
	}
	if !found {
		return nil
	}
	return winner.parser
}

// PluginUsageDetailPresent reports whether detail carries accounting a plugin
// parser reported, so an event that only carries a first-token flag does not
// overwrite stream totals with zeros.
func PluginUsageDetailPresent(detail usage.Detail) bool {
	return hasNonZeroTokenUsage(detail) || hasStructuredUsageDetail(detail)
}

// logPluginUsageParserPanic records a recovered parser panic. The recover()
// call itself must stay in the deferred closure that guards the plugin call.
func logPluginUsageParserPanic(method string, value any) {
	log.WithField("method", method).Errorf("helps: plugin usage parser panic recovered: %v\n%s", value, debug.Stack())
}

func safePluginParseResponseUsage(parser PluginUsageParser, protocol string, payload []byte) (detail usage.Detail, handled bool) {
	defer func() {
		if value := recover(); value != nil {
			logPluginUsageParserPanic("ParseResponseUsage", value)
			detail = usage.Detail{}
			handled = false
		}
	}()
	return parser.ParseResponseUsage(protocol, payload)
}

func safePluginObserveStreamUsage(parser PluginUsageParser, protocol string, payload []byte, buffer *StreamUsageBuffer) (handled bool) {
	defer func() {
		if value := recover(); value != nil {
			logPluginUsageParserPanic("ObserveStreamUsage", value)
			handled = false
		}
	}()
	return parser.ObserveStreamUsage(protocol, payload, buffer)
}

func safePluginObserveStreamTTFT(parser PluginUsageParser, protocol string, payload []byte, reporter *UsageReporter) (handled bool) {
	defer func() {
		if value := recover(); value != nil {
			logPluginUsageParserPanic("ObserveStreamTTFT", value)
			handled = false
		}
	}()
	return parser.ObserveStreamTTFT(protocol, payload, reporter)
}
