package pluginhost

import (
	"reflect"
	"testing"

	coreusage "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func int64Value(value int64) *int64 { return &value }

func float64Value(value float64) *float64 { return &value }

func boolValue(value bool) *bool { return &value }

// populatedUsageDetail fills every usage counter so a conversion regression in
// any single field fails the round trip.
func populatedUsageDetail() coreusage.Detail {
	iterations := []coreusage.IterationUsage{{
		Type:                     "message",
		Model:                    "custom-model",
		InputTokens:              int64Value(11),
		OutputTokens:             int64Value(12),
		ThinkingTokens:           int64Value(13),
		ReasoningTokens:          int64Value(14),
		CacheReadInputTokens:     int64Value(15),
		CacheCreationInputTokens: int64Value(16),
		CacheCreation5mTokens:    int64Value(17),
		CacheCreation1hTokens:    int64Value(18),
		CacheCreation:            &coreusage.CacheDetails{Mode: "explicit", TTL: "5m", ByTTL: map[string]int64{"5m": 19}},
	}}
	return coreusage.Detail{
		InputTokens:              1,
		OutputTokens:             2,
		ReasoningTokens:          3,
		CachedTokens:             4,
		CacheReadTokens:          5,
		CacheCreationTokens:      6,
		TotalTokens:              7,
		ResponseServiceTier:      "priority",
		CacheCreation5mTokens:    int64Value(8),
		CacheCreation30mTokens:   int64Value(9),
		CacheCreation1hTokens:    int64Value(10),
		CacheCreation12hTokens:   int64Value(11),
		TextInputTokens:          int64Value(12),
		ImageInputTokens:         int64Value(13),
		AudioInputTokens:         int64Value(14),
		VideoInputTokens:         int64Value(15),
		FileInputTokens:          int64Value(16),
		CachedTextTokens:         int64Value(17),
		CachedImageTokens:        int64Value(18),
		CachedAudioTokens:        int64Value(19),
		TextOutputTokens:         int64Value(20),
		ImageOutputTokens:        int64Value(21),
		AudioOutputTokens:        int64Value(22),
		AcceptedPredictionTokens: int64Value(23),
		RejectedPredictionTokens: int64Value(24),
		CacheDetails: &coreusage.CacheDetails{
			Mode:                    "explicit",
			TTL:                     "1h",
			Retention:               "long",
			Ephemeral5mInputTokens:  int64Value(25),
			Ephemeral30mInputTokens: int64Value(26),
			Ephemeral1hInputTokens:  int64Value(27),
			Ephemeral12hInputTokens: int64Value(28),
			ByTTL:                   map[string]int64{"1h": 29},
		},
		WebSearchRequests: int64Value(30),
		ImageCount:        int64Value(31),
		RequestedImageDetails: &coreusage.ImageDetails{
			Size:           "1024x1024",
			Resolution:     "high",
			ImageSize:      "large",
			AspectRatio:    "1:1",
			Quality:        "hd",
			Background:     "opaque",
			OutputFormat:   "png",
			ResponseFormat: "b64_json",
			MimeType:       "image/png",
			InputFidelity:  "high",
		},
		ImageDetails: &coreusage.ImageDetails{Size: "512x512", Quality: "standard"},
		MediaCounts: &coreusage.MediaCounts{
			PromptMedia:     int64Value(32),
			CompletionMedia: int64Value(33),
			PromptAudio:     int64Value(34),
			AudioSeconds:    float64Value(35.5),
		},
		ToolUsageDetails: &coreusage.ToolUsageDetails{
			WebSearchCalls:         int64Value(36),
			WebSearchQueries:       int64Value(37),
			WebFetchCalls:          int64Value(38),
			NumSearchResults:       int64Value(39),
			NumSourcesUsed:         int64Value(40),
			NumServerSideToolsUsed: int64Value(41),
			ToolCallsRequested:     int64Value(42),
			ToolCallsExecuted:      int64Value(43),
			XSearchCalls:           int64Value(44),
			XPostsFetched:          int64Value(45),
			XUsersFetched:          int64Value(46),
			CodeExecutionCalls:     int64Value(47),
			FileSearchCalls:        int64Value(48),
			MCPCalls:               int64Value(49),
			DocumentSearchCalls:    int64Value(50),
			ImageGenerationCalls:   int64Value(51),
			Extra:                  map[string]int64{"custom": 52},
		},
		Iterations: &iterations,
		CostDetails: &coreusage.CostDetails{
			Cost:                             float64Value(0.25),
			CostInUSDTicks:                   int64Value(53),
			IsBYOK:                           boolValue(true),
			UpstreamInferenceCost:            float64Value(0.5),
			UpstreamInferencePromptCost:      float64Value(0.6),
			UpstreamInferenceCompletionsCost: float64Value(0.7),
		},
		Speed:               "42.5",
		InferenceGeo:        "us",
		UpstreamServiceTier: "flex",
	}
}

func TestUsageDetailPluginRoundTripKeepsEveryCounter(t *testing.T) {
	original := populatedUsageDetail()
	pluginDetail := pluginUsageDetailFromCore(original)
	restored := coreUsageDetailFromPlugin(pluginDetail)
	if !reflect.DeepEqual(original, restored) {
		t.Fatalf("round trip lost counters:\noriginal = %#v\nrestored = %#v", original, restored)
	}
}

func TestUsageDetailPluginContractCoversHostCounters(t *testing.T) {
	// TokenBreakdown is host-derived accounting and is intentionally not exposed
	// to plugins; every other host counter must exist on the plugin contract so a
	// plugin parser can report it.
	excluded := map[string]struct{}{"TokenBreakdown": {}}
	coreType := reflect.TypeOf(coreusage.Detail{})
	pluginType := reflect.TypeOf(pluginapi.UsageDetail{})
	pluginFields := make(map[string]reflect.StructField, pluginType.NumField())
	for index := 0; index < pluginType.NumField(); index++ {
		field := pluginType.Field(index)
		pluginFields[field.Name] = field
	}
	for index := 0; index < coreType.NumField(); index++ {
		coreField := coreType.Field(index)
		if _, skip := excluded[coreField.Name]; skip {
			continue
		}
		pluginField, ok := pluginFields[coreField.Name]
		if !ok {
			t.Fatalf("plugin usage contract is missing host counter %q", coreField.Name)
		}
		if coreField.Type.Kind() != pluginField.Type.Kind() {
			t.Fatalf("%q kind = %s, want %s", coreField.Name, pluginField.Type.Kind(), coreField.Type.Kind())
		}
		delete(pluginFields, coreField.Name)
	}
	for name := range pluginFields {
		t.Fatalf("plugin usage contract declares counter %q that the host cannot fill", name)
	}
}
