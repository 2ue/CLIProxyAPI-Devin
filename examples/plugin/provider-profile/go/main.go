// Package main is a reference CLIProxyAPI provider plugin.
//
// It shows the complete shape of a service provider delivered as a plugin:
// credentials (auth.parse / auth.refresh), execution (executor.execute and
// executor.execute_stream), a model catalog (model.static), provider profiles
// (display name plus native web search capability), and usage accounting for a
// wire format the host does not know (usage.formats / usage.parse).
//
// Build it as a shared library and drop it into the host's plugin directory:
//
//	go build -buildmode=c-shared -o provider-profile.so .
package main

/*
#include <stdint.h>
#include <stdlib.h>

typedef struct {
	void* ptr;
	size_t len;
} cliproxy_buffer;

typedef int (*cliproxy_host_call_fn)(void*, const char*, const uint8_t*, size_t, cliproxy_buffer*);
typedef void (*cliproxy_host_free_fn)(void*, size_t);

typedef struct {
	uint32_t abi_version;
	void* host_ctx;
	cliproxy_host_call_fn call;
	cliproxy_host_free_fn free_buffer;
} cliproxy_host_api;

typedef int (*cliproxy_plugin_call_fn)(const char*, const uint8_t*, size_t, cliproxy_buffer*);
typedef void (*cliproxy_plugin_free_fn)(void*, size_t);
typedef void (*cliproxy_plugin_shutdown_fn)(void);

typedef struct {
	uint32_t abi_version;
	cliproxy_plugin_call_fn call;
	cliproxy_plugin_free_fn free_buffer;
	cliproxy_plugin_shutdown_fn shutdown;
} cliproxy_plugin_api;

extern int cliproxyHostCall(void*, const char*, const uint8_t*, size_t, cliproxy_buffer*);
extern void cliproxyHostFree(void*, size_t);
extern int cliproxyPluginCall(char*, uint8_t*, size_t, cliproxy_buffer*);
extern void cliproxyPluginFree(void*, size_t);
extern void cliproxyPluginShutdown(void);

static void store_host_api(const cliproxy_host_api* host) {
	(void)host;
}
*/
import "C"

import (
	"encoding/json"
	"net/http"
	"strings"
	"unsafe"
)

const (
	abiVersion = 1
	// schemaVersion opts into provider profiles and the usage parser capability.
	schemaVersion = 11
	// providerKey is the provider identity this plugin owns.
	providerKey = "acme-chat"
	// wireFormat is the response format the executor emits and the usage parser reads.
	wireFormat = "acme-wire"
)

type envelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *envelopeError  `json:"error,omitempty"`
}

type envelopeError struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	HTTPStatus int    `json:"http_status,omitempty"`
}

type registration struct {
	SchemaVersion uint32       `json:"schema_version"`
	Metadata      metadata     `json:"metadata"`
	Capabilities  capabilities `json:"capabilities"`
}

type metadata struct {
	Name             string `json:"Name"`
	Version          string `json:"Version"`
	Author           string `json:"Author"`
	GitHubRepository string `json:"GitHubRepository"`
	Logo             string `json:"Logo"`
}

type providerProfile struct {
	Provider    string `json:"provider"`
	DisplayName string `json:"display_name,omitempty"`
	WebSearch   *bool  `json:"web_search,omitempty"`
}

type capabilities struct {
	AuthProvider          bool              `json:"auth_provider"`
	Executor              bool              `json:"executor"`
	ExecutorModelScope    string            `json:"executor_model_scope"`
	ExecutorInputFormats  []string          `json:"executor_input_formats"`
	ExecutorOutputFormats []string          `json:"executor_output_formats"`
	ModelRegistrar        bool              `json:"model_registrar"`
	UsageParser           bool              `json:"usage_parser"`
	ProviderProfiles      []providerProfile `json:"provider_profiles"`
}

type authData struct {
	Provider    string         `json:"Provider"`
	ID          string         `json:"ID"`
	FileName    string         `json:"FileName"`
	Label       string         `json:"Label"`
	StorageJSON []byte         `json:"StorageJSON"`
	Metadata    map[string]any `json:"Metadata"`
}

type modelInfo struct {
	ID                         string   `json:"ID"`
	Object                     string   `json:"Object"`
	OwnedBy                    string   `json:"OwnedBy"`
	DisplayName                string   `json:"DisplayName"`
	SupportedGenerationMethods []string `json:"SupportedGenerationMethods"`
	ContextLength              int      `json:"ContextLength"`
	MaxCompletionTokens        int      `json:"MaxCompletionTokens"`
	UserDefined                bool     `json:"UserDefined"`
}

type executorResponse struct {
	Payload []byte              `json:"Payload"`
	Headers map[string][]string `json:"Headers,omitempty"`
}

type executorStreamChunk struct {
	Payload []byte `json:"Payload"`
}

type executorStreamResponse struct {
	Headers map[string][]string   `json:"headers,omitempty"`
	Chunks  []executorStreamChunk `json:"chunks"`
}

type usageParseRequest struct {
	Format  string `json:"Format"`
	Phase   string `json:"Phase"`
	Payload []byte `json:"Payload"`
}

type usageDetail struct {
	InputTokens  int64 `json:"InputTokens"`
	OutputTokens int64 `json:"OutputTokens"`
	TotalTokens  int64 `json:"TotalTokens"`
}

type usageParseResponse struct {
	Handled    bool        `json:"Handled"`
	Detail     usageDetail `json:"Detail"`
	FirstToken bool        `json:"FirstToken"`
}

func main() {}

//export cliproxy_plugin_init
func cliproxy_plugin_init(host *C.cliproxy_host_api, plugin *C.cliproxy_plugin_api) C.int {
	if plugin == nil {
		return 1
	}
	C.store_host_api(host)
	plugin.abi_version = C.uint32_t(abiVersion)
	plugin.call = C.cliproxy_plugin_call_fn(C.cliproxyPluginCall)
	plugin.free_buffer = C.cliproxy_plugin_free_fn(C.cliproxyPluginFree)
	plugin.shutdown = C.cliproxy_plugin_shutdown_fn(C.cliproxyPluginShutdown)
	return 0
}

//export cliproxyPluginCall
func cliproxyPluginCall(method *C.char, request *C.uint8_t, requestLen C.size_t, response *C.cliproxy_buffer) C.int {
	if response != nil {
		response.ptr = nil
		response.len = 0
	}
	if method == nil {
		writeResponse(response, errorEnvelope("invalid_method", "method is required"))
		return 1
	}
	var body []byte
	if request != nil && requestLen > 0 {
		body = C.GoBytes(unsafe.Pointer(request), C.int(requestLen))
	}
	raw, errHandle := handleMethod(C.GoString(method), body)
	if errHandle != nil {
		writeResponse(response, errorEnvelope("plugin_error", errHandle.Error()))
		return 1
	}
	writeResponse(response, raw)
	return 0
}

//export cliproxyPluginFree
func cliproxyPluginFree(ptr unsafe.Pointer, len C.size_t) {
	if ptr != nil {
		C.free(ptr)
	}
	_ = len
}

//export cliproxyPluginShutdown
func cliproxyPluginShutdown() {}

func handleMethod(method string, body []byte) ([]byte, error) {
	switch method {
	case "plugin.register", "plugin.reconfigure":
		webSearch := true
		return okEnvelope(registration{
			SchemaVersion: schemaVersion,
			Metadata: metadata{
				Name:             "provider-profile-example",
				Version:          "0.1.0",
				Author:           "example",
				GitHubRepository: "https://github.com/router-for-me/CLIProxyAPI",
				Logo:             "https://example.invalid/provider-profile.png",
			},
			Capabilities: capabilities{
				AuthProvider:          true,
				Executor:              true,
				ExecutorModelScope:    "both",
				ExecutorInputFormats:  []string{"chat-completions"},
				ExecutorOutputFormats: []string{"chat-completions"},
				ModelRegistrar:        true,
				UsageParser:           true,
				ProviderProfiles: []providerProfile{{
					Provider:    providerKey,
					DisplayName: "Acme Chat",
					WebSearch:   &webSearch,
				}},
			},
		})
	case "auth.identifier":
		return okEnvelope(map[string]any{"identifier": providerKey})
	case "auth.parse":
		var req struct {
			Provider string          `json:"Provider"`
			FileName string          `json:"FileName"`
			RawJSON  json.RawMessage `json:"RawJSON"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		return okEnvelope(map[string]any{
			"Handled": true,
			"Auth": authData{
				Provider:    providerKey,
				ID:          providerKey,
				FileName:    req.FileName,
				Label:       "Acme Chat",
				StorageJSON: req.RawJSON,
				Metadata:    map[string]any{"type": providerKey},
			},
		})
	case "auth.refresh":
		return okEnvelope(map[string]any{"Auth": authData{Provider: providerKey, ID: providerKey, StorageJSON: []byte(`{"type":"acme-chat"}`)}})
	case "executor.identifier":
		return okEnvelope(map[string]any{"identifier": providerKey})
	case "executor.execute":
		return okEnvelope(executorResponse{
			Payload: buildCompletion(body),
			Headers: map[string][]string{"content-type": {"application/json"}},
		})
	case "executor.execute_stream":
		return okEnvelope(executorStreamResponse{
			Headers: map[string][]string{"content-type": {"text/event-stream"}},
			Chunks: []executorStreamChunk{{
				Payload: []byte("data: {\"delta\":\"hello\",\"acme_usage\":{\"input\":5,\"output\":1}}\n\n"),
			}},
		})
	case "executor.count_tokens":
		return okEnvelope(executorResponse{Payload: []byte(`{"total_tokens":0}`)})
	case "model.static", "model.for_auth":
		return okEnvelope(map[string]any{
			"Provider": providerKey,
			"Models": []modelInfo{{
				ID:                         "acme-chat-1",
				Object:                     "model",
				OwnedBy:                    providerKey,
				DisplayName:                "Acme Chat 1",
				SupportedGenerationMethods: []string{"chat"},
				ContextLength:              32768,
				MaxCompletionTokens:        4096,
				UserDefined:                true,
			}},
		})
	case "usage.formats":
		// The host registers this parser for the formats listed here.
		return okEnvelope(map[string]any{"formats": []string{wireFormat, "chat-completions"}})
	case "usage.parse":
		var req usageParseRequest
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		return okEnvelope(parseUsage(req))
	default:
		return errorEnvelope("unknown_method", "unknown method: "+method), nil
	}
}

// parseUsage reports the accounting a plugin provider knows about its own wire
// format. The host merges stream events with the same monotonic rules it applies
// to built-in formats, so each event reports only what it carries.
func parseUsage(req usageParseRequest) usageParseResponse {
	switch req.Phase {
	case "stream_ttft":
		return usageParseResponse{Handled: true, FirstToken: strings.Contains(string(req.Payload), `"delta"`)}
	case "stream_event":
		if !strings.Contains(string(req.Payload), "acme_usage") {
			return usageParseResponse{Handled: false}
		}
	}
	var payload struct {
		Usage struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
			TotalTokens      int64 `json:"total_tokens"`
		} `json:"usage"`
		AcmeUsage struct {
			Input  int64 `json:"input"`
			Output int64 `json:"output"`
		} `json:"acme_usage"`
	}
	if err := json.Unmarshal(streamPayload(req.Payload), &payload); err != nil {
		return usageParseResponse{Handled: false}
	}
	detail := usageDetail{
		InputTokens:  payload.Usage.PromptTokens + payload.AcmeUsage.Input,
		OutputTokens: payload.Usage.CompletionTokens + payload.AcmeUsage.Output,
		TotalTokens:  payload.Usage.TotalTokens,
	}
	if detail.TotalTokens == 0 {
		detail.TotalTokens = detail.InputTokens + detail.OutputTokens
	}
	return usageParseResponse{Handled: true, Detail: detail}
}

// streamPayload strips the SSE framing so a stream event decodes like a body.
func streamPayload(payload []byte) []byte {
	trimmed := strings.TrimSpace(string(payload))
	trimmed = strings.TrimPrefix(trimmed, "data:")
	return []byte(strings.TrimSpace(trimmed))
}

// buildCompletion echoes the request model back inside a minimal completion.
func buildCompletion(body []byte) []byte {
	model := "acme-chat-1"
	var req struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &req); err == nil && strings.TrimSpace(req.Model) != "" {
		model = req.Model
	}
	raw, _ := json.Marshal(map[string]any{
		"id":      "acme-chatcmpl-1",
		"object":  "chat.completion",
		"model":   model,
		"choices": []map[string]any{{"index": 0, "message": map[string]string{"role": "assistant", "content": "hello from a plugin provider"}, "finish_reason": "stop"}},
		"usage":   map[string]int64{"prompt_tokens": 5, "completion_tokens": 6, "total_tokens": 11},
	})
	return raw
}

func okEnvelope(result any) ([]byte, error) {
	raw, errMarshal := json.Marshal(result)
	if errMarshal != nil {
		return nil, errMarshal
	}
	return json.Marshal(envelope{OK: true, Result: json.RawMessage(raw)})
}

func errorEnvelope(code, message string) []byte {
	raw, _ := json.Marshal(envelope{
		OK:    false,
		Error: &envelopeError{Code: code, Message: message, HTTPStatus: http.StatusBadRequest},
	})
	return raw
}

func writeResponse(response *C.cliproxy_buffer, raw []byte) {
	if response == nil || len(raw) == 0 {
		return
	}
	ptr := C.CBytes(raw)
	if ptr == nil {
		return
	}
	response.ptr = ptr
	response.len = C.size_t(len(raw))
}
