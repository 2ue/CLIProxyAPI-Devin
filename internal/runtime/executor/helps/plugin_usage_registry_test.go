package helps

import (
	"context"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
)

type recordingUsageParser struct {
	formats         []string
	responseDetail  usage.Detail
	responseHandled bool
	streamDetail    usage.Detail
	streamHandled   bool
	firstToken      bool
	ttftHandled     bool
	panicOnCall     bool
	streamCalls     int
	ttftCalls       int
}

func (p *recordingUsageParser) ParseResponseUsage(protocol string, payload []byte) (usage.Detail, bool) {
	if p.panicOnCall {
		panic("usage parser exploded")
	}
	if !p.responseHandled {
		return usage.Detail{}, false
	}
	return p.responseDetail, true
}

func (p *recordingUsageParser) ObserveStreamUsage(protocol string, payload []byte, buffer *StreamUsageBuffer) bool {
	p.streamCalls++
	if p.panicOnCall {
		panic("usage parser exploded")
	}
	if !p.streamHandled {
		return false
	}
	ObserveMergedStreamUsage(buffer, p.streamDetail)
	return true
}

func (p *recordingUsageParser) ObserveStreamTTFT(protocol string, payload []byte, reporter *UsageReporter) bool {
	p.ttftCalls++
	if p.panicOnCall {
		panic("usage parser exploded")
	}
	if !p.ttftHandled {
		return false
	}
	if p.firstToken && reporter != nil {
		reporter.ObserveTokenEvent(true)
	}
	return true
}

func resetUsageParsers(t *testing.T) {
	t.Helper()
	ClearPluginUsageParsers()
	t.Cleanup(ClearPluginUsageParsers)
}

const chatCompletionPayload = `{"id":"chatcmpl-1","usage":{"prompt_tokens":11,"completion_tokens":5,"total_tokens":16}}`

const chatCompletionStreamLine = "data: {\"id\":\"chatcmpl-1\",\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":2,\"total_tokens\":9}}\n"

func TestParsePluginExecutorResponseUsageFallsBackWhenParserDeclines(t *testing.T) {
	resetUsageParsers(t)
	want := ParsePluginExecutorResponseUsage("chat-completions", []byte(chatCompletionPayload))
	if want.InputTokens == 0 || want.OutputTokens == 0 {
		t.Fatalf("baseline detail = %+v, want token counts", want)
	}

	RegisterPluginUsageParser("plugin-a", "chat-completions", 1, &recordingUsageParser{})
	got := ParsePluginExecutorResponseUsage("chat-completions", []byte(chatCompletionPayload))
	if got != want {
		t.Fatalf("declined parser changed built-in result: got %+v, want %+v", got, want)
	}
}

func TestParsePluginExecutorResponseUsagePrefersPluginDetail(t *testing.T) {
	resetUsageParsers(t)
	RegisterPluginUsageParser("plugin-a", "custom-wire", 1, &recordingUsageParser{
		responseHandled: true,
		responseDetail:  usage.Detail{InputTokens: 40, OutputTokens: 2, ReasoningTokens: 1, TotalTokens: 42},
	})
	got := ParsePluginExecutorResponseUsage("custom-wire", []byte(`{"tokens":{"in":40}}`))
	if got.InputTokens != 40 || got.OutputTokens != 2 || got.ReasoningTokens != 1 || got.TotalTokens != 42 {
		t.Fatalf("detail = %+v, want plugin counters", got)
	}
}

func TestParsePluginExecutorResponseUsagePanicFallsBackToBuiltin(t *testing.T) {
	resetUsageParsers(t)
	want := ParsePluginExecutorResponseUsage("chat-completions", []byte(chatCompletionPayload))
	RegisterPluginUsageParser("plugin-a", "chat-completions", 1, &recordingUsageParser{panicOnCall: true})
	got := ParsePluginExecutorResponseUsage("chat-completions", []byte(chatCompletionPayload))
	if got != want {
		t.Fatalf("panicking parser changed built-in result: got %+v, want %+v", got, want)
	}
}

func TestObservePluginExecutorStreamUsageUsesPluginParser(t *testing.T) {
	resetUsageParsers(t)
	parser := &recordingUsageParser{
		streamHandled: true,
		streamDetail:  usage.Detail{InputTokens: 3, OutputTokens: 4, TotalTokens: 7},
	}
	RegisterPluginUsageParser("plugin-a", "custom-wire", 1, parser)
	var buffer StreamUsageBuffer
	ObservePluginExecutorStreamUsage("custom-wire", []byte(`{"event":"tokens","in":3,"out":4}`), &buffer)
	if parser.streamCalls != 1 {
		t.Fatalf("stream calls = %d, want 1", parser.streamCalls)
	}
	detail, ok := buffer.Detail()
	if !ok || detail.InputTokens != 3 || detail.OutputTokens != 4 {
		t.Fatalf("buffer detail = %+v ok=%v, want plugin counters", detail, ok)
	}
}

func TestObservePluginExecutorStreamUsageFallsBackWhenParserDeclines(t *testing.T) {
	resetUsageParsers(t)
	var baseline StreamUsageBuffer
	ObservePluginExecutorStreamUsage("chat-completions", []byte(chatCompletionStreamLine), &baseline)
	baselineDetail, baselineOK := baseline.Detail()
	if !baselineOK {
		t.Fatal("baseline stream usage was not recorded")
	}

	RegisterPluginUsageParser("plugin-a", "chat-completions", 1, &recordingUsageParser{})
	var observed StreamUsageBuffer
	ObservePluginExecutorStreamUsage("chat-completions", []byte(chatCompletionStreamLine), &observed)
	observedDetail, observedOK := observed.Detail()
	if !observedOK || observedDetail != baselineDetail {
		t.Fatalf("declined parser changed stream usage: got %+v ok=%v, want %+v", observedDetail, observedOK, baselineDetail)
	}
}

func TestObservePluginExecutorStreamTTFTHonorsFirstToken(t *testing.T) {
	resetUsageParsers(t)
	reporter := NewUsageReporter(context.Background(), "plugin-provider", "custom-model", nil)
	reporter.StartResponseTTFT()
	time.Sleep(2 * time.Millisecond)

	RegisterPluginUsageParser("plugin-a", "custom-wire", 1, &recordingUsageParser{ttftHandled: true, firstToken: true})
	ObservePluginExecutorStreamTTFT("custom-wire", reporter, []byte(`{"event":"delta"}`))
	if !reporter.IsTTFTSet() {
		t.Fatal("FirstToken did not record time-to-first-token")
	}
}

func TestObservePluginExecutorStreamTTFTFallsBackWhenParserDeclines(t *testing.T) {
	resetUsageParsers(t)
	reporter := NewUsageReporter(context.Background(), "codex", "gpt-5.6-luna", nil)
	reporter.StartResponseTTFT()
	time.Sleep(2 * time.Millisecond)

	parser := &recordingUsageParser{}
	RegisterPluginUsageParser("plugin-a", "codex", 1, parser)
	ObservePluginExecutorStreamTTFT("codex", reporter, []byte(`{"type":"response.created","response":{"id":"resp_1"}}`))
	if parser.ttftCalls != 1 {
		t.Fatalf("ttft calls = %d, want 1", parser.ttftCalls)
	}
	if reporter.IsTTFTSet() {
		t.Fatal("a created event must not record token time-to-first-token")
	}

	ObservePluginExecutorStreamTTFT("codex", reporter, []byte(`{"type":"response.output_text.delta","delta":"hi"}`))
	if !reporter.IsTTFTSet() {
		t.Fatal("built-in detection did not run after the parser declined")
	}
}

func TestRegisterPluginUsageParserSemantics(t *testing.T) {
	resetUsageParsers(t)
	low := &recordingUsageParser{}
	high := &recordingUsageParser{responseHandled: true, responseDetail: usage.Detail{InputTokens: 9}}
	if !RegisterPluginUsageParser("plugin-low", "wire", 1, low) {
		t.Fatal("first registration was rejected")
	}
	if !RegisterPluginUsageParser("plugin-high", "wire", 0, high) {
		t.Fatal("the registration was not stored")
	}
	if got := ParsePluginExecutorResponseUsage("wire", []byte(`{}`)); got.InputTokens != 0 {
		t.Fatalf("detail = %+v, want the incumbent parser to keep answering", got)
	}
	if !RegisterPluginUsageParser("plugin-high", "wire", 2, high) {
		t.Fatal("a higher-priority owner was rejected")
	}
	if got := ParsePluginExecutorResponseUsage("wire", []byte(`{}`)); got.InputTokens != 9 {
		t.Fatalf("detail = %+v, want the high-priority parser", got)
	}
	if RegisterPluginUsageParser("", "wire", 5, high) {
		t.Fatal("registration without an owner was accepted")
	}
	if RegisterPluginUsageParser("plugin-x", "   ", 5, high) {
		t.Fatal("registration without a protocol was accepted")
	}
	if RegisterPluginUsageParser("plugin-x", "wire", 5, nil) {
		t.Fatal("nil parser registration was accepted")
	}

	UnregisterPluginUsageParsers("plugin-high")
	if got := ParsePluginExecutorResponseUsage("wire", []byte(`{}`)); got.InputTokens != 0 {
		t.Fatalf("detail = %+v, want no plugin answer after unregister", got)
	}
	UnregisterPluginUsageParsers("plugin-high")
	UnregisterPluginUsageParsers("")

	if !PluginUsageParsersConfigured() {
		t.Fatal("PluginUsageParsersConfigured() = false, want true for plugin-low")
	}
	UnregisterPluginUsageParsers("plugin-low")
	if PluginUsageParsersConfigured() {
		t.Fatal("PluginUsageParsersConfigured() = true after every owner unregistered")
	}
}

func TestRegisterPluginUsageParserNormalizesProtocol(t *testing.T) {
	resetUsageParsers(t)
	RegisterPluginUsageParser("plugin-a", "  Custom-Wire ", 1, &recordingUsageParser{
		responseHandled: true,
		responseDetail:  usage.Detail{InputTokens: 5},
	})
	if got := ParsePluginExecutorResponseUsage("CUSTOM-WIRE", []byte(`{}`)); got.InputTokens != 5 {
		t.Fatalf("detail = %+v, want normalized protocol lookup", got)
	}
}

func TestPluginUsageDetailPresent(t *testing.T) {
	if PluginUsageDetailPresent(usage.Detail{}) {
		t.Fatal("empty detail reported as present")
	}
	if !PluginUsageDetailPresent(usage.Detail{InputTokens: 1}) {
		t.Fatal("token detail reported as absent")
	}
	if !PluginUsageDetailPresent(usage.Detail{ToolUsageDetails: &usage.ToolUsageDetails{}}) {
		t.Fatal("structured detail reported as absent")
	}
}
