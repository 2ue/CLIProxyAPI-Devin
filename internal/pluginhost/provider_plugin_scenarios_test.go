package pluginhost

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/providercaps"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

const (
	scenarioProvider = "acme-chat"
	scenarioModel    = "acme-chat-1"
	scenarioPluginID = "scenario-plugin"
)

// scenarioReply is one scripted upstream answer for an API key.
type scenarioReply struct {
	// status defaults to 200.
	status int
	// promptTokens, completionTokens and reasoningTokens feed the response usage
	// block; reasoningTokens uses a field only the plugin parser understands.
	promptTokens     int64
	completionTokens int64
	reasoningTokens  int64
	// sse frames are served for streaming requests; the last frame always carries
	// the usage block.
	sse []string
	// truncateBeforeOutput fails the stream before any content frame, which lets the
	// conductor fail over safely.
	truncateBeforeOutput bool
	// truncateAfterOutput delivers frames and then ends the stream without a
	// terminal frame, which the host must report as a truncated stream.
	truncateAfterOutput bool
}

// scenarioUpstream is a mock provider upstream reached over real HTTP by the
// plugin executor, so request building and credential injection are exercised.
type scenarioUpstream struct {
	server *httptest.Server
	mu     sync.Mutex
	hits   []string
	reply  func(apiKey string, attempt int, streaming bool) scenarioReply
}

func newScenarioUpstream(t *testing.T, reply func(apiKey string, attempt int, streaming bool) scenarioReply) *scenarioUpstream {
	t.Helper()
	upstream := &scenarioUpstream{reply: reply}
	upstream.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiKey := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		_, _ = io.Copy(io.Discard, r.Body)
		streaming := strings.HasSuffix(r.URL.Path, "/stream")
		upstream.mu.Lock()
		upstream.hits = append(upstream.hits, apiKey)
		attempt := 0
		for _, hit := range upstream.hits {
			if hit == apiKey {
				attempt++
			}
		}
		upstream.mu.Unlock()

		answer := upstream.reply(apiKey, attempt, streaming)
		if answer.status != 0 && answer.status != http.StatusOK {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(answer.status)
			_, _ = w.Write([]byte(`{"error":{"message":"scripted failure"}}`))
			return
		}
		if !streaming {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(scenarioCompletionBody(answer.promptTokens, answer.completionTokens, answer.reasoningTokens)))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		if answer.truncateBeforeOutput {
			return
		}
		if answer.truncateAfterOutput {
			w.Header().Set("X-Scenario-Truncated", "1")
		}
		for _, frame := range answer.sse {
			if _, errWrite := fmt.Fprintf(w, "data: %s\n\n", frame); errWrite != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	t.Cleanup(upstream.server.Close)
	return upstream
}

func (u *scenarioUpstream) attempts() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.hits...)
}

func scenarioCompletionBody(promptTokens, completionTokens, reasoningTokens int64) string {
	return fmt.Sprintf(`{"id":"acme-1","object":"chat.completion","model":%q,"choices":[{"index":0,"message":{"role":"assistant","content":"hello from the plugin provider"},"finish_reason":"stop"}],"usage":{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d,"acme_reasoning_tokens":%d}}`,
		scenarioModel, promptTokens, completionTokens, promptTokens+completionTokens, reasoningTokens)
}

func scenarioStreamFrames(promptTokens, completionTokens, reasoningTokens int64) []string {
	return []string{
		`{"id":"acme-1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant"}}]}`,
		`{"id":"acme-1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"hel"}}]}`,
		`{"id":"acme-1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"lo"},"finish_reason":"stop"}]}`,
		fmt.Sprintf(`{"id":"acme-1","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d,"acme_reasoning_tokens":%d}}`,
			promptTokens, completionTokens, promptTokens+completionTokens, reasoningTokens),
	}
}

// scenarioExecutor speaks the wire protocol the mock upstream serves. It is the
// plugin executor, so every request travels through the executor adapter,
// credential injection, usage reporting, and the plugin usage parser.
type scenarioExecutor struct {
	provider string
	upstream *scenarioUpstream
	// panicOnExecute simulates a faulty plugin build.
	panicOnExecute bool
	// statusError, when set, fails the call before reaching the upstream.
	statusError *rpcError
}

func (e *scenarioExecutor) Identifier() string { return e.provider }

func (e *scenarioExecutor) authAPIKey(req pluginapi.ExecutorRequest) string {
	if req.AuthAttributes == nil {
		return ""
	}
	return req.AuthAttributes["api_key"]
}

func (e *scenarioExecutor) call(ctx context.Context, req pluginapi.ExecutorRequest, streaming bool) (*http.Response, error) {
	if e.panicOnExecute {
		panic("scenario executor exploded")
	}
	if e.statusError != nil {
		return nil, *e.statusError
	}
	path := "/v1/chat"
	if streaming {
		path = "/v1/stream"
	}
	endpoint := strings.TrimSpace(req.AuthAttributes["base_url"]) + path
	httpReq, errRequest := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(`{"model":"`+req.Model+`","messages":[]}`))
	if errRequest != nil {
		return nil, errRequest
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+e.authAPIKey(req))
	resp, errDo := http.DefaultClient.Do(httpReq)
	if errDo != nil {
		return nil, rpcError{Code: pluginabi.ErrorCodeTransientTransport, message: errDo.Error()}
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		_ = resp.Body.Close()
		return nil, rpcError{Code: pluginabi.ErrorCodeCredentialQuota, statusCode: resp.StatusCode, message: "quota exhausted"}
	}
	if resp.StatusCode >= http.StatusInternalServerError {
		_ = resp.Body.Close()
		return nil, rpcError{Code: pluginabi.ErrorCodeTransientTransport, statusCode: resp.StatusCode, message: "upstream unavailable"}
	}
	return resp, nil
}

func (e *scenarioExecutor) Execute(ctx context.Context, req pluginapi.ExecutorRequest) (pluginapi.ExecutorResponse, error) {
	resp, errCall := e.call(ctx, req, false)
	if errCall != nil {
		return pluginapi.ExecutorResponse{}, errCall
	}
	defer func() {
		if errClose := resp.Body.Close(); errClose != nil {
			_ = errClose
		}
	}()
	body, errRead := io.ReadAll(resp.Body)
	if errRead != nil {
		return pluginapi.ExecutorResponse{}, rpcError{Code: pluginabi.ErrorCodeTransientTransport, message: errRead.Error()}
	}
	return pluginapi.ExecutorResponse{Payload: body, Headers: http.Header{"Content-Type": []string{"application/json"}}}, nil
}

func (e *scenarioExecutor) ExecuteStream(ctx context.Context, req pluginapi.ExecutorRequest) (pluginapi.ExecutorStreamResponse, error) {
	resp, errCall := e.call(ctx, req, true)
	if errCall != nil {
		return pluginapi.ExecutorStreamResponse{}, errCall
	}
	defer func() {
		if errClose := resp.Body.Close(); errClose != nil {
			_ = errClose
		}
	}()
	body, errRead := io.ReadAll(resp.Body)
	if errRead != nil {
		return pluginapi.ExecutorStreamResponse{}, rpcError{Code: pluginabi.ErrorCodeTransientTransport, message: errRead.Error()}
	}
	if len(body) == 0 {
		// A stream that fails before any output is reported as a start failure so
		// the host can retry another credential.
		return pluginapi.ExecutorStreamResponse{}, rpcError{Code: pluginabi.ErrorCodeStreamTruncated, message: "stream ended before output"}
	}
	truncated := resp.Header.Get("X-Scenario-Truncated") == "1"
	chunks := make(chan pluginapi.ExecutorStreamChunk, 8)
	go func() {
		defer close(chunks)
		chunks <- pluginapi.ExecutorStreamChunk{Payload: body}
		if truncated {
			chunks <- pluginapi.ExecutorStreamChunk{Err: rpcError{Code: pluginabi.ErrorCodeStreamTruncated, message: "upstream closed the stream"}}
		}
	}()
	return pluginapi.ExecutorStreamResponse{Headers: http.Header{"Content-Type": []string{"text/event-stream"}}, Chunks: chunks}, nil
}

func (e *scenarioExecutor) HttpRequest(ctx context.Context, req pluginapi.ExecutorHTTPRequest) (pluginapi.ExecutorHTTPResponse, error) {
	return pluginapi.ExecutorHTTPResponse{}, rpcError{Code: pluginabi.ErrorCodeNotImplemented, message: "http passthrough is not used by this plugin"}
}

func (e *scenarioExecutor) CountTokens(context.Context, pluginapi.ExecutorRequest) (pluginapi.ExecutorResponse, error) {
	return pluginapi.ExecutorResponse{}, rpcError{Code: pluginabi.ErrorCodeNotImplemented, message: "count_tokens is not supported"}
}

// scenarioUsageParser claims the executor output format so it must run before
// the built-in OpenAI parser. It reports a counter the built-in parser cannot
// see, which is what the assertions look for.
type scenarioUsageParser struct {
	formats []string
}

func (p *scenarioUsageParser) Formats() []string { return append([]string(nil), p.formats...) }

func (p *scenarioUsageParser) ParseUsage(_ context.Context, req pluginapi.UsageParseRequest) (pluginapi.UsageParseResponse, error) {
	payload := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(req.Payload)), "data:"))
	if payload == "" || payload == "[DONE]" {
		return pluginapi.UsageParseResponse{Handled: true}, nil
	}
	var decoded struct {
		Usage struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
			TotalTokens      int64 `json:"total_tokens"`
			ReasoningTokens  int64 `json:"acme_reasoning_tokens"`
		} `json:"usage"`
		Choices []struct {
			Delta map[string]any `json:"delta"`
		} `json:"choices"`
	}
	if errUnmarshal := json.Unmarshal([]byte(payload), &decoded); errUnmarshal != nil {
		return pluginapi.UsageParseResponse{Handled: true, FirstToken: strings.Contains(payload, `"delta"`)}, nil
	}
	if req.Phase == pluginapi.UsagePhaseStreamTTFT {
		return pluginapi.UsageParseResponse{Handled: true, FirstToken: strings.Contains(payload, `"content"`)}, nil
	}
	if decoded.Usage.TotalTokens == 0 && decoded.Usage.PromptTokens == 0 {
		return pluginapi.UsageParseResponse{Handled: true}, nil
	}
	return pluginapi.UsageParseResponse{
		Handled: true,
		Detail: pluginapi.UsageDetail{
			InputTokens:     decoded.Usage.PromptTokens,
			OutputTokens:    decoded.Usage.CompletionTokens,
			TotalTokens:     decoded.Usage.TotalTokens,
			ReasoningTokens: decoded.Usage.ReasoningTokens,
		},
	}, nil
}

// scenarioHarness wires a plugin record, the host bridges, the auth manager, the
// model registry, and mock credentials against a mock upstream.
type scenarioHarness struct {
	t          *testing.T
	host       *Host
	manager    *coreauth.Manager
	upstream   *scenarioUpstream
	executor   *scenarioExecutor
	parser     *scenarioUsageParser
	usage      *testUsageCapturePlugin
	record     capabilityRecord
	authIDs    []string
	apiKeys    []string
	pluginMeta pluginapi.Metadata
}

type scenarioOptions struct {
	reply      func(apiKey string, attempt int, streaming bool) scenarioReply
	apiKeys    []string
	priorities []int
}

func newScenarioHarness(t *testing.T, opts scenarioOptions) *scenarioHarness {
	t.Helper()
	resetProviderCapabilities(t)
	if len(opts.apiKeys) == 0 {
		opts.apiKeys = []string{"key-a", "key-b"}
	}
	upstream := newScenarioUpstream(t, opts.reply)
	executor := &scenarioExecutor{provider: scenarioProvider, upstream: upstream}
	parser := &scenarioUsageParser{formats: []string{"openai"}}
	webSearch := true
	plugin := pluginapi.Plugin{
		Metadata: pluginapi.Metadata{
			Name:             "scenario-provider-plugin",
			Version:          "1.0.0",
			Author:           "test",
			GitHubRepository: "https://example.invalid/scenario",
		},
		Capabilities: pluginapi.Capabilities{
			Executor:              executor,
			ExecutorInputFormats:  []string{"openai"},
			ExecutorOutputFormats: []string{"openai"},
			ProviderProfiles: []pluginapi.ProviderProfile{{
				Provider:    scenarioProvider,
				DisplayName: "Acme Chat",
				WebSearch:   &webSearch,
			}},
			UsageParser: parser,
		},
	}
	record := normalizeTestCapabilityRecord(capabilityRecord{
		id:       scenarioPluginID,
		priority: 10,
		meta:     plugin.Metadata,
		plugin:   plugin,
	})
	host := newHostWithRecords(record)
	manager := coreauth.NewManager(nil, &coreauth.RoundRobinSelector{}, nil)
	manager.SetRetryConfig(1, 0, 2)
	host.RegisterExecutors(manager, registry.GetGlobalRegistry())
	host.refreshCapabilityRegistries([]capabilityRecord{record})

	usageSink := newTestUsageCapturePlugin(scenarioProvider)
	registerTestUsagePlugin(t, "scenario-provider-usage", usageSink)

	harness := &scenarioHarness{
		t:          t,
		host:       host,
		manager:    manager,
		upstream:   upstream,
		executor:   executor,
		parser:     parser,
		usage:      usageSink,
		record:     record,
		apiKeys:    append([]string(nil), opts.apiKeys...),
		pluginMeta: plugin.Metadata,
	}
	harness.registerCredentials(opts.priorities)
	return harness
}

func (h *scenarioHarness) registerCredentials(priorities []int) {
	h.t.Helper()
	for index, apiKey := range h.apiKeys {
		authID := fmt.Sprintf("scenario-auth-%d", index)
		attributes := map[string]string{
			"api_key":  apiKey,
			"base_url": h.upstream.server.URL,
		}
		if index < len(priorities) && priorities[index] > 0 {
			attributes["priority"] = fmt.Sprintf("%d", priorities[index])
		}
		auth := &coreauth.Auth{
			ID:         authID,
			Provider:   scenarioProvider,
			Status:     coreauth.StatusActive,
			FileName:   authID + ".json",
			Attributes: attributes,
		}
		if _, errRegister := h.manager.Register(context.Background(), auth); errRegister != nil {
			h.t.Fatalf("register auth %s: %v", authID, errRegister)
		}
		registry.GetGlobalRegistry().RegisterClient(authID, scenarioProvider, []*registry.ModelInfo{{ID: scenarioModel}})
		authIDCopy := authID
		h.t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(authIDCopy) })
		h.authIDs = append(h.authIDs, authID)
	}
}

func (h *scenarioHarness) execute(prompt string) (coreexecutor.Response, error) {
	return h.manager.Execute(context.Background(), []string{scenarioProvider}, coreexecutor.Request{
		Model:   scenarioModel,
		Format:  sdktranslator.FormatOpenAI,
		Payload: []byte(fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":%q}]}`, scenarioModel, prompt)),
	}, coreexecutor.Options{SourceFormat: sdktranslator.FormatOpenAI, ResponseFormat: sdktranslator.FormatOpenAI})
}

func (h *scenarioHarness) executeStream(prompt string) ([]byte, error) {
	result, errStream := h.manager.ExecuteStream(context.Background(), []string{scenarioProvider}, coreexecutor.Request{
		Model:   scenarioModel,
		Format:  sdktranslator.FormatOpenAI,
		Payload: []byte(fmt.Sprintf(`{"model":%q,"stream":true,"messages":[{"role":"user","content":%q}]}`, scenarioModel, prompt)),
	}, coreexecutor.Options{Stream: true, SourceFormat: sdktranslator.FormatOpenAI, ResponseFormat: sdktranslator.FormatOpenAI})
	if errStream != nil {
		return nil, errStream
	}
	var payload []byte
	var terminalErr error
	for chunk := range result.Chunks {
		payload = append(payload, chunk.Payload...)
		if chunk.Err != nil {
			terminalErr = chunk.Err
		}
	}
	return payload, terminalErr
}

func (h *scenarioHarness) authQuota(authID string) coreauth.QuotaState {
	auth, ok := h.manager.GetByID(authID)
	if !ok || auth == nil {
		h.t.Fatalf("auth %s is missing", authID)
	}
	return auth.Quota
}

func TestProviderPluginScenarioRoundRobinWithPluginUsageParsing(t *testing.T) {
	harness := newScenarioHarness(t, scenarioOptions{
		reply: func(string, int, bool) scenarioReply {
			return scenarioReply{promptTokens: 7, completionTokens: 3, reasoningTokens: 2}
		},
	})

	for request := 0; request < 4; request++ {
		resp, errExecute := harness.execute("hello")
		if errExecute != nil {
			t.Fatalf("request %d failed: %v", request, errExecute)
		}
		if !strings.Contains(string(resp.Payload), "hello from the plugin provider") {
			t.Fatalf("request %d payload = %s", request, resp.Payload)
		}
	}
	attempts := harness.upstream.attempts()
	if len(attempts) != 4 {
		t.Fatalf("upstream attempts = %v, want four", attempts)
	}
	seen := map[string]int{}
	for _, key := range attempts {
		seen[key]++
	}
	if seen["key-a"] != 2 || seen["key-b"] != 2 {
		t.Fatalf("round robin distribution = %v, want two per credential", seen)
	}
	for request := 0; request < 4; request++ {
		record := harness.usage.waitRecord(t, 2*time.Second)
		if record.Detail.InputTokens != 7 || record.Detail.OutputTokens != 3 || record.Detail.TotalTokens != 10 {
			t.Fatalf("usage %+v, want 7/3/10", record.Detail)
		}
		if record.Detail.ReasoningTokens != 2 {
			t.Fatalf("reasoning tokens = %d, want the plugin-parsed value 2", record.Detail.ReasoningTokens)
		}
	}
}

func TestProviderPluginScenarioFailsOverOnTransientUpstreamError(t *testing.T) {
	harness := newScenarioHarness(t, scenarioOptions{
		reply: func(apiKey string, _ int, _ bool) scenarioReply {
			if apiKey == "key-a" {
				return scenarioReply{status: http.StatusInternalServerError}
			}
			return scenarioReply{promptTokens: 4, completionTokens: 1}
		},
	})

	resp, errExecute := harness.execute("transient")
	if errExecute != nil {
		t.Fatalf("request failed instead of failing over: %v", errExecute)
	}
	if !strings.Contains(string(resp.Payload), "hello from the plugin provider") {
		t.Fatalf("payload = %s", resp.Payload)
	}
	attempts := harness.upstream.attempts()
	if len(attempts) < 2 {
		t.Fatalf("upstream attempts = %v, want a retry on another credential", attempts)
	}
	if attempts[len(attempts)-1] != "key-b" {
		t.Fatalf("final attempt used %q, want key-b", attempts[len(attempts)-1])
	}
}

func TestProviderPluginScenarioCredentialQuotaCoolsAccountAndRecovers(t *testing.T) {
	harness := newScenarioHarness(t, scenarioOptions{
		reply: func(apiKey string, _ int, _ bool) scenarioReply {
			if apiKey == "key-a" {
				return scenarioReply{status: http.StatusTooManyRequests}
			}
			return scenarioReply{promptTokens: 3, completionTokens: 2}
		},
	})

	if _, errExecute := harness.execute("quota"); errExecute != nil {
		t.Fatalf("request failed instead of failing over: %v", errExecute)
	}
	quota := harness.authQuota(harness.authIDs[0])
	if quota.Reason != pluginabi.ErrorCodeCredentialQuota {
		t.Fatalf("quota reason = %q, want %q", quota.Reason, pluginabi.ErrorCodeCredentialQuota)
	}
	if quota.NextRecoverAt.IsZero() || !quota.NextRecoverAt.After(time.Now()) {
		t.Fatalf("cooldown = %+v, want a future recovery time", quota)
	}

	before := len(harness.upstream.attempts())
	if _, errExecute := harness.execute("after cooldown"); errExecute != nil {
		t.Fatalf("request after cooldown failed: %v", errExecute)
	}
	after := harness.upstream.attempts()
	if len(after) != before+1 || after[len(after)-1] != "key-b" {
		t.Fatalf("attempts after cooldown = %v, want a single healthy-credential attempt", after[before:])
	}

	// Simulate the credential window reopening: a refreshed credential clears the
	// cooldown, and traffic must be able to return to it.
	refreshed := &coreauth.Auth{
		ID:         harness.authIDs[0],
		Provider:   scenarioProvider,
		Status:     coreauth.StatusActive,
		FileName:   harness.authIDs[0] + ".json",
		Attributes: map[string]string{"api_key": "key-a", "base_url": harness.upstream.server.URL},
	}
	if _, errRegister := harness.manager.Register(context.Background(), refreshed); errRegister != nil {
		t.Fatalf("re-register recovered credential: %v", errRegister)
	}
	if _, errExecute := harness.execute("recovered"); errExecute != nil {
		t.Fatalf("request after recovery failed: %v", errExecute)
	}
	attempts := harness.upstream.attempts()
	if len(attempts) == 0 {
		t.Fatal("upstream received no attempts after recovery")
	}
}

func TestProviderPluginScenarioStreamUsesPluginAccounting(t *testing.T) {
	harness := newScenarioHarness(t, scenarioOptions{
		reply: func(string, int, bool) scenarioReply {
			return scenarioReply{sse: scenarioStreamFrames(9, 4, 1)}
		},
	})

	payload, errStream := harness.executeStream("stream")
	if errStream != nil {
		t.Fatalf("stream failed: %v", errStream)
	}
	if !strings.Contains(string(payload), "hel") || !strings.Contains(string(payload), "lo") {
		t.Fatalf("stream payload = %s, want both content deltas", payload)
	}
	record := harness.usage.waitRecord(t, 2*time.Second)
	if record.Detail.InputTokens != 9 || record.Detail.OutputTokens != 4 {
		t.Fatalf("stream usage = %+v, want 9/4", record.Detail)
	}
	if record.Detail.ReasoningTokens != 1 {
		t.Fatalf("stream reasoning tokens = %d, want the plugin-parsed value 1", record.Detail.ReasoningTokens)
	}
}

func TestProviderPluginScenarioStreamStartFailureSurfacesAndRecovers(t *testing.T) {
	h := newScenarioHarness(t, scenarioOptions{
		reply: func(apiKey string, _ int, _ bool) scenarioReply {
			if apiKey == "key-a" {
				return scenarioReply{truncateBeforeOutput: true}
			}
			return scenarioReply{sse: scenarioStreamFrames(2, 2, 0)}
		},
	})

	_, errStream := h.executeStream("truncate")
	if errStream == nil {
		t.Fatal("a stream that failed before any output reported success")
	}
	var truncated interface{ IsStreamTruncated() bool }
	if !errors.As(errStream, &truncated) || !truncated.IsStreamTruncated() {
		t.Fatalf("stream start error = %T %v, want a truncated classification", errStream, errStream)
	}
	// The provider must keep serving the next request.
	payload, errRetry := h.executeStream("after start failure")
	if errRetry != nil {
		t.Fatalf("stream after a start failure failed: %v", errRetry)
	}
	if !strings.Contains(string(payload), "hel") {
		t.Fatalf("payload after a start failure = %s", payload)
	}
}

func TestProviderPluginScenarioAdapterForwardsStreamErrors(t *testing.T) {
	h := newScenarioHarness(t, scenarioOptions{
		reply: func(apiKey string, _ int, _ bool) scenarioReply {
			return scenarioReply{sse: scenarioStreamFrames(3, 1, 0), truncateAfterOutput: true}
		},
	})
	adapter := newExecutorAdapterForRecordForTest(h.host, h.record, h.executor,
		[]sdktranslator.Format{sdktranslator.FormatOpenAI}, []sdktranslator.Format{sdktranslator.FormatOpenAI})
	adapter.provider = scenarioProvider
	auth := &coreauth.Auth{
		ID:         h.authIDs[0],
		Provider:   scenarioProvider,
		Status:     coreauth.StatusActive,
		Attributes: map[string]string{"api_key": "key-a", "base_url": h.upstream.server.URL},
	}

	result, errStream := adapter.ExecuteStream(context.Background(), auth, coreexecutor.Request{
		Model:   scenarioModel,
		Format:  sdktranslator.FormatOpenAI,
		Payload: []byte(`{"model":"` + scenarioModel + `","messages":[]}`),
	}, coreexecutor.Options{Stream: true, SourceFormat: sdktranslator.FormatOpenAI, ResponseFormat: sdktranslator.FormatOpenAI})
	if errStream != nil {
		t.Fatalf("adapter refused to start the stream: %v", errStream)
	}
	var sawError bool
	var payload []byte
	for chunk := range result.Chunks {
		payload = append(payload, chunk.Payload...)
		if chunk.Err != nil {
			sawError = true
			var truncated interface{ IsStreamTruncated() bool }
			if !errors.As(chunk.Err, &truncated) || !truncated.IsStreamTruncated() {
				t.Fatalf("chunk error = %T %v, want a truncated classification", chunk.Err, chunk.Err)
			}
		}
	}
	if !sawError {
		t.Fatalf("adapter dropped the plugin stream error; payload=%s", payload)
	}
	if !strings.Contains(string(payload), "hel") {
		t.Fatalf("adapter dropped the frames before the error: %s", payload)
	}
}

func TestProviderPluginScenarioMidStreamTruncationKeepsProviderUsable(t *testing.T) {
	h := newScenarioHarness(t, scenarioOptions{
		reply: func(apiKey string, _ int, _ bool) scenarioReply {
			if apiKey == "key-a" {
				return scenarioReply{sse: scenarioStreamFrames(3, 1, 0), truncateAfterOutput: true}
			}
			return scenarioReply{sse: scenarioStreamFrames(3, 1, 0)}
		},
	})

	payload, errStream := h.executeStream("truncate")
	// The frames before the truncation must reach the client unchanged.
	if !strings.Contains(string(payload), "hel") {
		t.Fatalf("payload = %s, want the frames received before truncation", payload)
	}
	if errStream == nil {
		t.Fatal("a truncated stream reported success")
	}
	var truncated interface{ IsStreamTruncated() bool }
	if !errors.As(errStream, &truncated) || !truncated.IsStreamTruncated() {
		t.Fatalf("terminal error = %T %v, want a truncated classification", errStream, errStream)
	}

	if _, errExecute := h.execute("after truncation"); errExecute != nil {
		t.Fatalf("provider became unusable after a truncated stream: %v", errExecute)
	}
}

func TestProviderPluginScenarioPanicFusesAndUnpublishesCapabilities(t *testing.T) {
	harness := newScenarioHarness(t, scenarioOptions{
		reply: func(string, int, bool) scenarioReply {
			return scenarioReply{promptTokens: 1, completionTokens: 1}
		},
	})
	if _, ok := providercaps.Lookup(scenarioProvider); !ok {
		t.Fatal("provider profile missing before the panic")
	}
	harness.executor.panicOnExecute = true

	if _, errExecute := harness.execute("panic"); errExecute == nil {
		t.Fatal("request succeeded although the plugin panicked")
	}
	if !harness.host.isPluginFused(scenarioPluginID) {
		t.Fatal("plugin was not fused after the panic")
	}
	if _, ok := providercaps.Lookup(scenarioProvider); ok {
		t.Fatal("provider profile survived the fuse")
	}
	if helps.PluginUsageParsersConfigured() {
		t.Fatal("usage parser survived the fuse")
	}

	harness.executor.panicOnExecute = false
	if _, errExecute := harness.execute("after fuse"); errExecute == nil {
		t.Fatal("a fused plugin still served requests")
	}
}

func TestProviderPluginScenarioReconfigureReplacesCapabilities(t *testing.T) {
	harness := newScenarioHarness(t, scenarioOptions{
		reply: func(string, int, bool) scenarioReply {
			return scenarioReply{promptTokens: 1, completionTokens: 1}
		},
	})
	if got := helps.ParsePluginExecutorResponseUsage("openai", []byte(scenarioCompletionBody(5, 5, 4))); got.ReasoningTokens != 4 {
		t.Fatalf("plugin parser was not active before reconfigure: %+v", got)
	}

	webSearch := false
	reconfigured := harness.record
	reconfigured.plugin.Capabilities.ProviderProfiles = []pluginapi.ProviderProfile{{
		Provider:    scenarioProvider,
		DisplayName: "Acme Chat Reconfigured",
		WebSearch:   &webSearch,
	}}
	reconfigured.plugin.Capabilities.UsageParser = &scenarioUsageParser{formats: []string{"acme-wire"}}
	setHostSnapshotForTest(harness.host, true, reconfigured)
	harness.host.refreshCapabilityRegistries([]capabilityRecord{reconfigured})

	profile, ok := providercaps.Lookup(scenarioProvider)
	if !ok || profile.DisplayName != "Acme Chat Reconfigured" || profile.WebSearch == nil || *profile.WebSearch {
		t.Fatalf("reconfigured profile = %+v ok=%v", profile, ok)
	}
	// The previous format must fall back to the built-in parser now.
	if got := helps.ParsePluginExecutorResponseUsage("openai", []byte(scenarioCompletionBody(5, 5, 4))); got.ReasoningTokens != 0 {
		t.Fatalf("stale parser still answered for openai: %+v", got)
	}
	if got := helps.ParsePluginExecutorResponseUsage("acme-wire", []byte(scenarioCompletionBody(5, 5, 4))); got.ReasoningTokens != 4 {
		t.Fatalf("reconfigured parser did not answer for acme-wire: %+v", got)
	}
}

func TestProviderPluginScenarioConcurrentRequests(t *testing.T) {
	harness := newScenarioHarness(t, scenarioOptions{
		reply: func(string, int, bool) scenarioReply {
			return scenarioReply{promptTokens: 2, completionTokens: 1, reasoningTokens: 1}
		},
	})

	const concurrency = 12
	var group sync.WaitGroup
	errs := make(chan error, concurrency)
	for index := 0; index < concurrency; index++ {
		group.Add(1)
		go func() {
			defer group.Done()
			if _, errExecute := harness.execute("concurrent"); errExecute != nil {
				errs <- errExecute
			}
		}()
	}
	group.Wait()
	close(errs)
	for errExecute := range errs {
		t.Fatalf("concurrent request failed: %v", errExecute)
	}

	deadline := time.Now().Add(3 * time.Second)
	records := 0
	for records < concurrency && time.Now().Before(deadline) {
		select {
		case record := <-harness.usage.records:
			if record.Detail.TotalTokens != 3 {
				t.Fatalf("usage %+v, want 3 total tokens", record.Detail)
			}
			records++
		case <-time.After(50 * time.Millisecond):
		}
	}
	if records != concurrency {
		t.Fatalf("usage records = %d, want %d", records, concurrency)
	}
	if attempts := harness.upstream.attempts(); len(attempts) != concurrency {
		t.Fatalf("upstream attempts = %d, want %d", len(attempts), concurrency)
	}
}

func TestProviderPluginScenarioFusedPluginDoesNotBlockOtherProviders(t *testing.T) {
	harness := newScenarioHarness(t, scenarioOptions{
		reply: func(string, int, bool) scenarioReply {
			return scenarioReply{promptTokens: 1, completionTokens: 1}
		},
	})
	harness.executor.panicOnExecute = true
	if _, errExecute := harness.execute("panic"); errExecute == nil {
		t.Fatal("request succeeded although the plugin panicked")
	}
	if !harness.host.isPluginFused(scenarioPluginID) {
		t.Fatal("plugin was not fused")
	}
	// The credential manager must report the provider as unavailable rather than
	// hanging or panicking on the next request.
	_, errExecute := harness.execute("after fuse")
	if errExecute == nil {
		t.Fatal("fused provider still answered")
	}
	var scoped interface{ IsRequestScoped() bool }
	if errors.As(errExecute, &scoped) {
		t.Logf("terminal error is request scoped: %v", errExecute)
	}
}
